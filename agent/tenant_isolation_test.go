package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

// callTenantIsolation mirrors matrixRun.call but drives TenantIsolation and
// decodes a tenantIsolationOutput from its data envelope. Reuses the same
// matrixShop/matrixRun test harness as auth_matrix_test.go (same package).
func (m *matrixRun) callTenantIsolation(ctx context.Context, in map[string]any) (tenantIsolationOutput, string) {
	m.t.Helper()
	m.shop.reset()
	raw, _ := json.Marshal(in)
	res, err := NewToolSet(nil, "worker").tenantIsolationTool().Call(ctx, raw, &actool.ToolContext{})
	if err != nil {
		m.t.Fatal(err)
	}
	text := res.Flatten()
	for _, secret := range []string{aliceSession, bobSession, adminToken} {
		if strings.Contains(text, secret) {
			m.t.Errorf("the result holds %q", secret)
		}
	}
	var out tenantIsolationOutput
	if res.IsError {
		return out, text
	}
	_, body, framed := strings.Cut(text, "field=tenant_isolation]]\n")
	body, _, closed := strings.Cut(body, "\n"+dataClosePrefix)
	if !framed || !closed {
		m.t.Fatalf("the result is not in a data envelope: %s", text)
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		m.t.Fatalf("%v: %s", err, body)
	}
	return out, text
}

func (r *tenantIsolationRow) classes() string {
	var out []string
	for _, c := range r.Results {
		out = append(out, c.Tenant+"="+c.Class)
	}
	return strings.Join(out, " ")
}

// TestTenantIsolationFlagsCrossTenantAccessAsAViolation reuses matrixShop
// (alice owns /api/orders/1001, anyone else who isn't anon gets it too -
// the same missing-check bug auth_matrix_test.go exercises) but frames
// alice and bob as two different tenants instead of two roles.
func TestTenantIsolationFlagsCrossTenantAccessAsAViolation(t *testing.T) {
	m := newMatrixRun(t)
	order := m.record("GET", "/api/orders/1001", "", session(aliceSession))
	bob := m.record("GET", "/api/me", "", session(bobSession))

	out, text := m.callTenantIsolation(m.ctx, map[string]any{
		"endpoints":    []string{order},
		"owner_tenant": "tenant_a",
		"other_tenants": []any{
			map[string]any{"label": "tenant_b", "exchange_id": bob},
		},
	})
	if len(out.Endpoints) != 1 {
		t.Fatalf("%d rows: %s", len(out.Endpoints), text)
	}
	row := out.Endpoints[0]
	// matrixShop denies only the fully anonymous request on this route (see
	// auth_matrix_test.go's TestAuthMatrixFindsTheMissingCheck: anon=denied,
	// any logged-in account=access_gap) - here tenant_b is the logged-in
	// account, so it alone is the cross-tenant violation.
	if got := row.classes(); got != "anon=denied tenant_b=cross_tenant_violation" {
		t.Fatalf("classes = %q: %s", got, text)
	}
	if out.Violations != 1 || out.AnonymousLeaks != 0 {
		t.Fatalf("violations=%d anonymous=%d, want 1 and 0: %s", out.Violations, out.AnonymousLeaks, text)
	}
	if out.OwnerTenant != "tenant_a" || len(out.TenantsTested) != 1 || out.TenantsTested[0] != "tenant_b" {
		t.Fatalf("owner_tenant/tenants_tested wrong: %+v", out)
	}
	for _, c := range row.Results {
		if c.Tenant == "tenant_b" && !c.Violation {
			t.Errorf("%s: expected Violation=true for class %s", c.Tenant, c.Class)
		}
		if c.Tenant == "anon" && c.Violation {
			t.Errorf("anon: expected Violation=false for class %s", c.Class)
		}
	}
}

// TestTenantIsolationDeniedIsNotAViolation uses the invoice endpoint, which
// matrixShop only lets alice read: every other tenant must be denied, so no
// violation should be reported.
func TestTenantIsolationDeniedIsNotAViolation(t *testing.T) {
	m := newMatrixRun(t)
	invoice := m.record("GET", "/api/invoices/2002", "", session(aliceSession))
	bob := m.record("GET", "/api/me", "", session(bobSession))

	out, text := m.callTenantIsolation(m.ctx, map[string]any{
		"endpoints":    []string{invoice},
		"owner_tenant": "tenant_a",
		"other_tenants": []any{
			map[string]any{"label": "tenant_b", "exchange_id": bob},
		},
	})
	if out.Violations != 0 || out.AnonymousLeaks != 0 {
		t.Fatalf("expected no violations on a correctly isolated endpoint, got violations=%d anonymous=%d: %s", out.Violations, out.AnonymousLeaks, text)
	}
	if got := out.Endpoints[0].classes(); got != "anon=denied tenant_b=denied" {
		t.Fatalf("classes = %q: %s", got, text)
	}
}

func TestTenantIsolationRejectsSelfComparison(t *testing.T) {
	m := newMatrixRun(t)
	order := m.record("GET", "/api/orders/1001", "", session(aliceSession))
	alice2 := m.record("GET", "/api/me", "", session(aliceSession))

	_, text := m.callTenantIsolation(m.ctx, map[string]any{
		"endpoints":    []string{order},
		"owner_tenant": "tenant_a",
		"other_tenants": []any{
			map[string]any{"label": "tenant_a", "exchange_id": alice2},
		},
	})
	if !strings.Contains(text, "cannot be tested against itself") {
		t.Fatalf("expected a self-comparison error, got: %s", text)
	}
}

func TestTenantIsolationRequiresOwnerTenantAndOtherTenants(t *testing.T) {
	m := newMatrixRun(t)
	order := m.record("GET", "/api/orders/1001", "", session(aliceSession))

	if _, text := m.callTenantIsolation(m.ctx, map[string]any{
		"endpoints": []string{order}, "owner_tenant": "", "other_tenants": []any{},
	}); !strings.Contains(text, "owner_tenant needs") {
		t.Fatalf("expected an owner_tenant validation error, got: %s", text)
	}

	bob := m.record("GET", "/api/me", "", session(bobSession))
	if _, text := m.callTenantIsolation(m.ctx, map[string]any{
		"endpoints": []string{order}, "owner_tenant": "anon", "other_tenants": []any{
			map[string]any{"label": "tenant_b", "exchange_id": bob},
		},
	}); !strings.Contains(text, "owner_tenant needs") {
		t.Fatalf("expected anon to be rejected as owner_tenant, got: %s", text)
	}
}

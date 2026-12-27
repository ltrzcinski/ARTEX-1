package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// Tenant isolation testing (P3 of the SaaS extension plan,
// docs/SAAS_EXTENSION_ROADMAP.md): "can an identity that belongs to one
// tenant reach another tenant's resources inside the same multi-tenant
// application". This is deliberately built as a thin, tenant-labeled wrapper
// around AuthMatrix's already-tested replay/compare/classify machinery
// (runAuthMatrix et al. in agent/auth_matrix.go) rather than a parallel
// implementation: the wire-sending, lease/stateful-mutation handling, access
// classification (traffic.ClassifyAccess) and evidence recording are exactly
// the same mechanics, replayed with the identities labeled by tenant instead
// of by role.
//
// What tenant isolation adds on top of AuthMatrix is framing, not mechanism:
// AuthMatrix's access_gap is a *lead* that needs owner/entitlement judgement
// (an admin role may legitimately see everything). A cross-tenant
// access_gap here needs no such judgement - by definition tenant B must
// never see tenant A's resource, so every cross_tenant_violation this tool
// reports is treated as reportable on its own, and the tool description
// below says so plainly instead of hedging the way authMatrixNote does.

const (
	tenantIsolationTool = "TenantIsolation"
)

const tenantIsolationRule = "\n- Multi-tenant SaaS isolation (one organization/workspace reaching another's data): once authenticated requests from two different tenants are recorded, use TenantIsolation instead of AuthMatrix for this specific question. Give it the owner tenant's endpoints and one or more other tenants' credentials: unlike AuthMatrix's access_gap (a lead that still needs an ownership judgement), a cross_tenant_violation here is reportable on its own - a resource one tenant owns must never be reachable from another tenant, full stop."

const tenantIsolationNote = "cross_tenant_violation: a different tenant received the owner tenant's content, or its mutation was accepted - report this. anonymous_exposure: the same resource is reachable with no credentials at all, a separate, usually more severe issue. denied/inconclusive rows need no finding by themselves. " +
	"Still read the exchanges with traffic_get before report_finding and cite owner.exchange_id and the exchange_id of the violating row: confirm the resource actually belongs to the owner tenant (a shared/public resource both tenants may legitimately see is not a violation)."

func tenantPrincipalSchema(description string, required ...any) map[string]any {
	schema := map[string]any{
		"type": "object", "description": description,
		"properties": map[string]any{
			"label":       map[string]any{"type": "string", "description": "the tenant's short identifier, such as tenant_b: letters, digits, _ and -, at most 24, distinct from the owner tenant"},
			"exchange_id": map[string]any{"type": "string", "description": "a recorded exchange of this task whose request carries this tenant's own credentials; preferred, they are reused without being shown"},
			"headers": map[string]any{
				"type": "array", "maxItems": authMatrixMaxHeaders,
				"description": "credential headers of this tenant's account, only when no recorded exchange carries them",
				"items": map[string]any{"type": "object", "properties": map[string]any{
					"name": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"},
				}, "required": []any{"name", "value"}},
			},
		},
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

type tenantIsolationInput struct {
	Endpoints      []string              `json:"endpoints"`
	OwnerTenant    string                `json:"owner_tenant"`
	Owner          *authMatrixPrincipal  `json:"owner"`
	OtherTenants   []authMatrixPrincipal `json:"other_tenants"`
	AllowMutations bool                  `json:"allow_mutations"`
}

func (t *ToolSet) tenantIsolationTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: tenantIsolationTool,
		Description: "Replay recorded requests that one tenant's owner account made, as one or more OTHER tenants, to find cross-tenant data exposure in a multi-tenant SaaS application. " +
			"For each endpoint it sends the request again as its owner tenant, then without credentials (anonymous exposure check), then as each other tenant's account, and classes every answer as cross_tenant_violation, denied, anonymous_exposure or inconclusive, with the recorded exchange_id of each request as evidence. " +
			"Unlike AuthMatrix (which compares roles within the same tenant and needs an entitlement judgement), a cross_tenant_violation here needs none: tenant boundaries are absolute, so it is reportable on its own once you confirm the resource actually belongs to the owner tenant. " +
			"Endpoints are exchange ids of this task on one origin, not URLs; to test another object, first record the owner tenant's request for it. " +
			fmt.Sprintf("Bounded: at most %d endpoints and %d requests per call, one at a time, no redirect followed; it stops on a rate limit or a bot check. ", authMatrixMaxEndpoints, authMatrixMaxRequests) +
			fmt.Sprintf("Only reads are sent by default. allow_mutations also sends state-changing requests, at most %d of them, each up to the first tenant it is accepted for: use it only against your own test tenants. ", authMatrixMaxMutations) +
			"Requests that hold a credential in their URL or body and logout routes are never sent. Credentials are never shown. Creates no finding.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"endpoints": map[string]any{
					"type": "array", "minItems": 1, "maxItems": authMatrixMaxEndpoints, "items": map[string]any{"type": "string"},
					"description": "exchange ids of requests recorded under the owner tenant's own account",
				},
				"owner_tenant": map[string]any{"type": "string", "description": "the tenant that owns the endpoints' resources, e.g. tenant_a: letters, digits, _ and -, at most 24"},
				"owner":        tenantPrincipalSchema("fresh credentials of the owner tenant, when the session in the endpoint exchanges has expired"),
				"other_tenants": map[string]any{
					"type": "array", "minItems": 1, "maxItems": authMatrixMaxIdentities,
					"items":       tenantPrincipalSchema("another tenant's account to test against the owner tenant", "label"),
					"description": "tenants that must never reach the owner tenant's resources; anonymous access is always tested too",
				},
				"allow_mutations": map[string]any{"type": "boolean", "description": "default false"},
			},
			"required": []any{"endpoints", "owner_tenant", "other_tenants"},
		},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in tenantIsolationInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("TenantIsolation: invalid input"), nil
			}
			out, err := runTenantIsolation(ctx, in)
			if err != nil {
				return actool.Errorf("TenantIsolation: " + err.Error()), nil
			}
			b, err := json.Marshal(out)
			if err != nil {
				return actool.Errorf("TenantIsolation: the result could not be encoded"), nil
			}
			env := newDataEnvelope()
			return actool.Text(tenantIsolationNote + env.intro() + "\n\n" + env.wrap("tenant_isolation", string(b))), nil
		},
	})
}

type tenantIsolationCell struct {
	Tenant    string `json:"tenant"`
	Class     string `json:"class"` // cross_tenant_violation | anonymous_exposure | denied | inconclusive
	Violation bool   `json:"violation"`
	authMatrixAnswer
	Reasons       []string `json:"reasons,omitempty"`
	SamePercent   int      `json:"same_percent,omitempty"`
	ChangedFields []string `json:"changed_fields,omitempty"`
}

type tenantIsolationRow struct {
	Endpoint         string                `json:"endpoint,omitempty"`
	SourceExchangeID string                `json:"source_exchange_id"`
	Mutation         bool                  `json:"mutation,omitempty"`
	NotSent          string                `json:"not_sent,omitempty"`
	Owner            *authMatrixAnswer     `json:"owner,omitempty"`
	Results          []tenantIsolationCell `json:"results,omitempty"`
}

type tenantIsolationOutput struct {
	Origin         string               `json:"origin"`
	OwnerTenant    string               `json:"owner_tenant"`
	TenantsTested  []string             `json:"tenants_tested"`
	RequestsSent   int                  `json:"requests_sent"`
	Violations     int                  `json:"cross_tenant_violations"`
	AnonymousLeaks int                  `json:"anonymous_exposures"`
	Stopped        string               `json:"stopped,omitempty"`
	Endpoints      []tenantIsolationRow `json:"endpoints"`
}

var tenantIsolationCrossClasses = map[string]bool{"access_gap": true, "public_identical": true}

// runTenantIsolation validates tenant-specific input, then delegates the
// actual replay/compare/classify work to runAuthMatrix (agent/auth_matrix.go)
// - see the package doc comment above for why.
func runTenantIsolation(ctx context.Context, in tenantIsolationInput) (*tenantIsolationOutput, error) {
	in.OwnerTenant = strings.TrimSpace(in.OwnerTenant)
	if !authMatrixLabelRe.MatchString(in.OwnerTenant) || strings.EqualFold(in.OwnerTenant, "anon") {
		return nil, errors.New("owner_tenant needs 1 to 24 letters, digits, _ or -, other than anon")
	}
	if len(in.OtherTenants) == 0 {
		return nil, errors.New("give at least one other tenant to test against the owner tenant")
	}
	for _, p := range in.OtherTenants {
		if strings.EqualFold(strings.TrimSpace(p.Label), in.OwnerTenant) {
			return nil, fmt.Errorf("tenant %s cannot be tested against itself; give a different owner_tenant or remove it from other_tenants", p.Label)
		}
	}

	matrixOut, err := runAuthMatrix(ctx, authMatrixInput{
		Endpoints:      in.Endpoints,
		Identities:     in.OtherTenants,
		Owner:          in.Owner,
		AllowMutations: in.AllowMutations,
	})
	if err != nil {
		return nil, err
	}

	out := &tenantIsolationOutput{
		Origin:       matrixOut.Origin,
		OwnerTenant:  in.OwnerTenant,
		RequestsSent: matrixOut.RequestsSent,
		Stopped:      matrixOut.Stopped,
	}
	for _, p := range in.OtherTenants {
		out.TenantsTested = append(out.TenantsTested, strings.TrimSpace(p.Label))
	}

	for _, row := range matrixOut.Endpoints {
		tr := tenantIsolationRow{
			Endpoint:         row.Endpoint,
			SourceExchangeID: row.SourceExchangeID,
			Mutation:         row.Mutation,
			NotSent:          row.NotSent,
			Owner:            row.Owner,
		}
		for _, c := range row.Results {
			cell := tenantIsolationCell{
				Tenant:           c.Identity,
				authMatrixAnswer: c.authMatrixAnswer,
				Reasons:          c.Reasons,
				SamePercent:      c.SamePercent,
				ChangedFields:    c.ChangedFields,
			}
			isAnon := c.Identity == "anon"
			switch {
			case isAnon && tenantIsolationCrossClasses[c.Class]:
				cell.Class, cell.Violation = "anonymous_exposure", true
				out.AnonymousLeaks++
			case !isAnon && tenantIsolationCrossClasses[c.Class]:
				cell.Class, cell.Violation = "cross_tenant_violation", true
				out.Violations++
			default:
				cell.Class = c.Class
			}
			tr.Results = append(tr.Results, cell)
		}
		out.Endpoints = append(out.Endpoints, tr)
	}
	return out, nil
}

package bounty

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestHackerOneClient(t *testing.T, srv *httptest.Server) *HackerOneClient {
	t.Helper()
	c, err := NewHackerOneClient("user", "token",
		WithHackerOneBaseURL(srv.URL),
		WithHackerOneHTTPClient(srv.Client()),
		WithHackerOneMinGap(0),
	)
	if err != nil {
		t.Fatalf("NewHackerOneClient: %v", err)
	}
	return c
}

func TestNewHackerOneClientRequiresCredentials(t *testing.T) {
	if _, err := NewHackerOneClient("", "token"); err == nil {
		t.Fatal("expected error for missing username")
	}
	if _, err := NewHackerOneClient("user", ""); err == nil {
		t.Fatal("expected error for missing token")
	}
}

func TestFetchScopeSplitsEligibility(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me/programs/acme/structured_scopes" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "user" || pass != "token" {
			t.Fatalf("missing/invalid basic auth: %q %q %v", user, pass, ok)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":   "1",
					"type": "structured-scope",
					"attributes": map[string]any{
						"asset_type":              "URL",
						"asset_identifier":        "*.example.com",
						"eligible_for_submission": true,
						"eligible_for_bounty":     true,
						"instruction":             "",
						"max_severity":            "critical",
					},
				},
				{
					"id":   "2",
					"type": "structured-scope",
					"attributes": map[string]any{
						"asset_type":              "URL",
						"asset_identifier":        "internal.example.com",
						"eligible_for_submission": false,
						"eligible_for_bounty":     false,
						"instruction":             "Do not test",
					},
				},
			},
			"links": map[string]any{},
		})
	}))
	defer srv.Close()

	c := newTestHackerOneClient(t, srv)
	scope, err := c.FetchScope(context.Background(), "acme")
	if err != nil {
		t.Fatalf("FetchScope: %v", err)
	}
	if len(scope.InScope) != 1 || scope.InScope[0].AssetIdentifier != "*.example.com" {
		t.Fatalf("expected one in-scope asset *.example.com, got %+v", scope.InScope)
	}
	if len(scope.OutOfScope) != 1 || scope.OutOfScope[0].AssetIdentifier != "internal.example.com" {
		t.Fatalf("expected one out-of-scope asset internal.example.com, got %+v", scope.OutOfScope)
	}
	if !scope.InScopeAsset("app.example.com") {
		t.Fatal("expected app.example.com to match wildcard *.example.com")
	}
	if scope.InScopeAsset("internal.example.com") {
		t.Fatal("internal.example.com must never be reported in-scope")
	}
}

func TestFetchScopePaginates(t *testing.T) {
	calls := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "1", "type": "structured-scope", "attributes": map[string]any{
						"asset_type": "URL", "asset_identifier": "a.example.com", "eligible_for_submission": true,
					}},
				},
				"links": map[string]any{"next": srv.URL + "/me/programs/acme/structured_scopes?page[number]=2"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "2", "type": "structured-scope", "attributes": map[string]any{
					"asset_type": "URL", "asset_identifier": "b.example.com", "eligible_for_submission": true,
				}},
			},
			"links": map[string]any{},
		})
	}))
	defer srv.Close()

	c := newTestHackerOneClient(t, srv)
	scope, err := c.FetchScope(context.Background(), "acme")
	if err != nil {
		t.Fatalf("FetchScope: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 paginated calls, got %d", calls)
	}
	if len(scope.InScope) != 2 {
		t.Fatalf("expected 2 in-scope assets across pages, got %d", len(scope.InScope))
	}
}

func TestSubmitReportSendsExpectedPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/reports" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body h1ReportCreateRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if body.Data.Type != "report" {
			t.Fatalf("expected type=report, got %q", body.Data.Type)
		}
		if body.Data.Attributes.Title != "Cross-tenant IDOR on /invoices/{id}" {
			t.Fatalf("unexpected title %q", body.Data.Attributes.Title)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":   "999",
				"type": "report",
				"attributes": map[string]any{
					"title": body.Data.Attributes.Title,
					"url":   "https://hackerone.com/reports/999",
				},
			},
		})
	}))
	defer srv.Close()

	c := newTestHackerOneClient(t, srv)
	weakness := 213
	result, err := c.SubmitReport(context.Background(), ReportSubmission{
		ProgramHandle:            "acme",
		Title:                    "Cross-tenant IDOR on /invoices/{id}",
		VulnerabilityInformation: "## Summary\nUser A can read Tenant B's invoice.",
		Severity:                 "high",
		AssetIdentifier:          "api.example.com",
		WeaknessID:               &weakness,
	})
	if err != nil {
		t.Fatalf("SubmitReport: %v", err)
	}
	if result.ExternalID != "999" || result.URL != "https://hackerone.com/reports/999" {
		t.Fatalf("unexpected result %+v", result)
	}
}

func TestSubmitReportRejectsIncompleteInput(t *testing.T) {
	c := newTestHackerOneClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("no HTTP call expected for invalid input")
	})))
	if _, err := c.SubmitReport(context.Background(), ReportSubmission{Title: "x"}); err == nil {
		t.Fatal("expected error for missing program handle")
	}
	if _, err := c.SubmitReport(context.Background(), ReportSubmission{ProgramHandle: "acme"}); err == nil {
		t.Fatal("expected error for missing title/body")
	}
}

func TestDoRetriesOnceOn429(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}, "links": map[string]any{}})
	}))
	defer srv.Close()

	c := newTestHackerOneClient(t, srv)
	c.minGap = 0
	if _, err := c.FetchScope(context.Background(), "acme"); err != nil {
		t.Fatalf("FetchScope after one 429: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected exactly 2 calls (1 retry), got %d", calls)
	}
}

func TestInScopeAssetIgnoresIneligibleInScopeEntries(t *testing.T) {
	scope := ProgramScope{
		InScope: []ScopeAsset{
			{AssetIdentifier: "*.example.com", EligibleForSubmission: true},
			{AssetIdentifier: "staging.example.com", EligibleForSubmission: false},
		},
	}
	if !scope.InScopeAsset("app.example.com") {
		t.Fatal("expected wildcard match")
	}
	if scope.InScopeAsset("staging.example.com") {
		t.Fatal("an InScope entry marked ineligible must still not match")
	}
}

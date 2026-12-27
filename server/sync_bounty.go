package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/bounty"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

// Bug bounty platform integration (HackerOne first).
//
// Unlike ScopeSentry (an MCP data source, see sync_scopesentry.go), HackerOne's
// API is a plain REST/JSON:API that a user-installed MCP server cannot be
// expected to expose, so this talks to it with a native Go client
// (bounty.HackerOneClient) and stores its own company-scoped credentials in
// bounty_credentials (db/bounty_credentials.go) instead of the mcp_servers
// table.
//
// Scope import and report submission are both explicit, operator-triggered
// calls - nothing here runs on a schedule or reacts to a finding being
// created. Pulling scope (bountyScopePull) never writes anything; only
// bountyScopeImport does, and only with assets the platform itself marked
// eligible_for_submission (bounty.ToScopeInputs never converts anything
// else). Submitting a report (bountySubmitReport) requires the caller to
// name the in-scope asset the finding is about and refuses to proceed if
// bounty.ProgramScope.InScopeAsset says no.

const bountyPlatformHackerOne = "hackerone"

func companyIDFromPath(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

// hackerOneClientFor builds a HackerOneClient from the company's saved
// credentials for programHandle. Returns (nil, nil, false) when none is
// saved yet (not an error - the caller should say so to the operator).
func (s *Server) hackerOneClientFor(companyID int64, programHandle string) (*bounty.HackerOneClient, *db.BountyCredential, error) {
	pg := s.m.pg
	if pg == nil {
		return nil, nil, nil
	}
	cred, ok, err := pg.BountyCredentialByHandle(companyID, bountyPlatformHackerOne, programHandle)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, nil
	}
	cl, err := bounty.NewHackerOneClient(cred.APIUsername, cred.APIToken)
	if err != nil {
		return nil, nil, err
	}
	return cl, &cred, nil
}

// ---------- GET /api/companies/{id}/bounty/credentials ----------

func (s *Server) bountyListCredentials(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, 400, "invalid company id")
		return
	}
	creds, err := pg.BountyCredentials(companyID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	// Mask the token the same way other secrets are masked in list responses -
	// the UI only ever needs to know a credential exists, not its value.
	out := make([]map[string]any, 0, len(creds))
	for _, c := range creds {
		out = append(out, map[string]any{
			"id":             c.ID,
			"platform":       c.Platform,
			"program_handle": c.ProgramHandle,
			"api_username":   c.APIUsername,
			"created_at":     c.CreatedAt,
			"updated_at":     c.UpdatedAt,
		})
	}
	writeJSON(w, 200, map[string]any{"credentials": out})
}

// ---------- POST /api/companies/{id}/bounty/credentials ----------

func (s *Server) bountySaveCredentials(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, 400, "invalid company id")
		return
	}
	var body struct {
		Platform      string `json:"platform"`
		ProgramHandle string `json:"program_handle"`
		APIUsername   string `json:"api_username"`
		APIToken      string `json:"api_token"`
	}
	if decode(w, r, &body) != nil {
		return
	}
	if body.Platform == "" {
		body.Platform = bountyPlatformHackerOne
	}
	cred, err := pg.UpsertBountyCredential(companyID, db.BountyCredentialInput{
		Platform:      body.Platform,
		ProgramHandle: body.ProgramHandle,
		APIUsername:   body.APIUsername,
		APIToken:      body.APIToken,
	})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"id": cred.ID, "platform": cred.Platform, "program_handle": cred.ProgramHandle})
}

// ---------- DELETE /api/companies/{id}/bounty/credentials/{credID} ----------

func (s *Server) bountyDeleteCredentials(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, 400, "invalid company id")
		return
	}
	credID, err := strconv.ParseInt(r.PathValue("credID"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid credential id")
		return
	}
	if err := pg.DeleteBountyCredential(companyID, credID); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": true})
}

// ---------- GET /api/companies/{id}/bounty/scope?program=<handle> ----------
// Read-only: fetches and returns the program's current scope split into
// in-scope/out-of-scope. Imports nothing.

func (s *Server) bountyScopePull(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, 400, "invalid company id")
		return
	}
	programHandle := strings.TrimSpace(r.URL.Query().Get("program"))
	if programHandle == "" {
		writeErr(w, 400, "program is required")
		return
	}
	cl, _, err := s.hackerOneClientFor(companyID, programHandle)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if cl == nil {
		writeErr(w, 404, "no saved HackerOne credentials for this company and program; save credentials first")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	scope, err := cl.FetchScope(ctx, programHandle)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"summary":      bounty.ScopeSummary(scope),
		"in_scope":     scope.InScope,
		"out_of_scope": scope.OutOfScope,
		"fetched_at":   scope.FetchedAt,
	})
}

// ---------- POST /api/companies/{id}/bounty/scope/import ----------
// Re-fetches the program's current scope (never trusts a cached one from a
// prior pull) and imports only its eligible, in-scope assets into the
// company's existing scope via AddScopeInputsChecked - the same path an
// operator typing scope lines into the UI goes through.

func (s *Server) bountyScopeImport(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, 400, "invalid company id")
		return
	}
	var body struct {
		ProgramHandle string `json:"program_handle"`
		Reason        string `json:"reason"`
	}
	if decode(w, r, &body) != nil {
		return
	}
	body.ProgramHandle = strings.TrimSpace(body.ProgramHandle)
	if body.ProgramHandle == "" {
		writeErr(w, 400, "program_handle is required")
		return
	}
	cl, _, err := s.hackerOneClientFor(companyID, body.ProgramHandle)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if cl == nil {
		writeErr(w, 404, "no saved HackerOne credentials for this company and program; save credentials first")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	scope, err := cl.FetchScope(ctx, body.ProgramHandle)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "hackerone:" + body.ProgramHandle
	}
	added, skipped, invalid, errs, err := pg.Companies().AddScopeInputsChecked(companyID, bounty.ToScopeInputs(scope), reason, true)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"summary":               bounty.ScopeSummary(scope),
		"added":                 added,
		"skipped":               skipped,
		"invalid":               invalid,
		"errors":                errs,
		"out_of_scope_excluded": len(scope.OutOfScope),
	})
}

// ---------- POST /api/findings/{id}/bounty/submit ----------
// Submits one already-recorded finding to HackerOne as a report. Requires
// the caller to confirm which in-scope asset the finding is about; refuses
// if that asset is not in the program's current (re-fetched) scope.

func (s *Server) bountySubmitFinding(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	findingID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid finding id")
		return
	}
	var body struct {
		CompanyID       int64  `json:"company_id"`
		ProgramHandle   string `json:"program_handle"`
		AssetIdentifier string `json:"asset_identifier"`
		WeaknessID      *int   `json:"weakness_id,omitempty"`
	}
	if decode(w, r, &body) != nil {
		return
	}
	body.ProgramHandle = strings.TrimSpace(body.ProgramHandle)
	body.AssetIdentifier = strings.TrimSpace(body.AssetIdentifier)
	if body.CompanyID == 0 || body.ProgramHandle == "" || body.AssetIdentifier == "" {
		writeErr(w, 400, "company_id, program_handle and asset_identifier are required")
		return
	}

	finding, err := pg.GetFinding(findingID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if finding == nil {
		writeErr(w, 404, "finding not found")
		return
	}

	cl, _, err := s.hackerOneClientFor(body.CompanyID, body.ProgramHandle)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if cl == nil {
		writeErr(w, 404, "no saved HackerOne credentials for this company and program; save credentials first")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	scope, err := cl.FetchScope(ctx, body.ProgramHandle)
	if err != nil {
		writeErr(w, 502, "could not re-verify scope before submitting: "+err.Error())
		return
	}
	if !scope.InScopeAsset(body.AssetIdentifier) {
		writeErr(w, 403, "asset "+body.AssetIdentifier+" is not currently in scope for program "+body.ProgramHandle+"; refusing to submit")
		return
	}

	title := finding.Name
	if title == "" {
		title = finding.VulnClass
	}
	result, err := cl.SubmitReport(ctx, bounty.ReportSubmission{
		ProgramHandle:            body.ProgramHandle,
		Title:                    title,
		VulnerabilityInformation: report.SingleFindingMarkdown(finding, time.Now()),
		Severity:                 db.NormalizeSeverity(finding.Severity),
		AssetIdentifier:          body.AssetIdentifier,
		WeaknessID:               body.WeaknessID,
	})
	if err != nil {
		writeErr(w, 502, "hackerone rejected the submission: "+err.Error())
		return
	}

	if _, err := pg.SetFindingReportState(findingID, db.FindingReportSubmitted); err != nil {
		// The report was created on HackerOne even though this local state
		// update failed - surface both facts rather than hiding the success.
		writeJSON(w, 207, map[string]any{
			"external_id": result.ExternalID,
			"url":         result.URL,
			"warning":     "report was submitted to HackerOne but updating the local finding state failed: " + err.Error(),
		})
		return
	}
	writeJSON(w, 200, map[string]any{"external_id": result.ExternalID, "url": result.URL})
}

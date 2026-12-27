---
name: hackerone
description: "Import a HackerOne program's scope into ARTEX and submit confirmed findings back to HackerOne as reports. Invoke this skill when the task involves a bug bounty program, HackerOne scope, or submitting a vulnerability report to a platform."
---

# HackerOne bug bounty integration

Uses ARTEX's native `bounty` package (`bounty.HackerOneClient`), not an MCP server — HackerOne's API is a plain REST/JSON:API, authenticated with an API username + API token, so there is no `mcp__HackerOne__*` tool prefix the way `mcp__ScopeSentry__*` works. See `bounty/hackerone.go` and `bounty/scope.go` for the Go implementation this skill drives.

## 1. Preparation

### 1.1 Get HackerOne API credentials

1. Log in to HackerOne as the program member who will run testing.
2. Go to **Settings -> API Token** and generate a token.
3. Save the **API identifier (username)** and the **API token** — the token is shown only once.

### 1.2 Confirm the engagement is authorized

Before fetching scope or submitting anything:
- Confirm the HackerOne program handle (the slug in `https://hackerone.com/<handle>`).
- Confirm the operator actually has an active, authorized role on that program — this skill does not, and cannot, verify authorization on its own; it only talks to whatever program handle and credentials it is given.

## 2. Pulling scope (read-only, safe to run early)

Call `bounty.NewHackerOneClient(apiUsername, apiToken)` then `FetchScope(ctx, programHandle)`. This returns a `bounty.ProgramScope` split into:
- `InScope` — assets with `eligible_for_submission = true`. These, and only these, are what `bounty.ToScopeInputs(scope)` converts into ARTEX `db.ScopeInput` values for `CompanyStore.AddScopeInputsChecked`.
- `OutOfScope` — every asset that is not eligible for submission. **Never** treat anything from this list as testable, even if it looks related to (e.g. a subdomain of) an in-scope wildcard.

Before importing, show the operator `bounty.ScopeSummary(scope)` and the actual asset list, and get explicit confirmation — scope import changes what ARTEX will treat as an authorized target, so it is an approval-gated action like any other company-scope edit, not a background sync.

Asset types ARTEX does not yet model as a domain/IP/CIDR (mobile app ids, source repositories, hardware, "OTHER") are imported as `keyword` scope entries rather than guessed into something that would make ARTEX start sending traffic at them. If the program's actual testing target is one of those (e.g. a mobile app), say so explicitly to the operator instead of silently skipping it.

## 3. Testing

Once scope is imported, testing follows ARTEX's normal workflow and the other relevant skills (`api-security`, `api-recon`, etc.) and policy engines (`AuthMatrix` for IDOR/BOLA/BFLA, egress/guard for rate limits). This skill does not add new testing techniques — it only governs how a HackerOne program's own policy constrains and feeds that testing:
- Respect `Instruction` and `MaxSeverity` on each in-scope asset if the program sets them.
- Respect the program's own rate-limit and testing-window policy text (HackerOne's structured scope does not always encode this machine-readably — read the program's policy page).

## 4. Submitting a finding

A finding must be:
1. Already recorded in ARTEX with evidence (the normal finding lifecycle), **and**
2. Confirmed by the operator as ready to submit (never submit automatically just because a finding was created — this is the same approval gate the manual report-state UI uses).

Then:
1. Confirm the finding's asset is covered by `scope.InScopeAsset(identifier)` — if false, stop and tell the operator; do not submit.
2. Render the body with `report.SingleFindingMarkdown(finding, time.Now())` (already produces Markdown suitable for HackerOne's `vulnerability_information` field).
3. Call `client.SubmitReport(ctx, bounty.ReportSubmission{...})` with that body, the finding's title, and (if known) a HackerOne weakness id.
4. On success, call `db.SetFindingReportState(findingID, db.FindingReportSubmitted)` so the finding's existing report-state machine reflects reality, and store `SubmissionResult.URL` wherever the operator can see it.
5. When HackerOne later triages the report (accepted/duplicate/not-applicable), reflect that back with the matching `db.FindingReport*` state — this skill does not yet poll or receive webhooks for that; it must be updated manually until that is built (see the "Continuous Security" item in `docs/ARCHITECTURE.md`'s SaaS extension roadmap).

## 5. Rate limits

`bounty.HackerOneClient` already paces itself (minimum gap between requests, one retry on HTTP 429 honoring `Retry-After`). Do not add a loop that calls `FetchScope` or `SubmitReport` in a tight loop expecting it to go faster — it won't, by design.

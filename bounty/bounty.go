// Package bounty integrates ARTEX with external bug bounty / vulnerability
// disclosure platforms (HackerOne first; Bugcrowd and Intigriti are meant to
// implement the same Platform interface later).
//
// It is deliberately self-contained: it does not change any existing table
// or package. The two places it touches existing ARTEX state are both
// read/write through already-published APIs:
//   - scope: platform in-scope assets are handed to db.ParseScopeInput /
//     CompanyStore.AddScope exactly as an operator typing them into the UI
//     would be (see scope.go). Out-of-scope / ineligible assets are kept in
//     the Platform's own ProgramScope and are never added to company scope,
//     so a target the program excludes can never become "in scope" through
//     this integration by omission or bug - it has to be explicitly allowed.
//   - submission: a finding's lifecycle after submission is tracked with
//     the existing db.FindingReport* state machine
//     (db.SetFindingReportState), the same one the manual UI/API flow uses.
//
// Scope and submission are kept as two independent calls (never implicit):
// nothing in this package submits a report or trusts a scope answer without
// the caller explicitly invoking FetchScope / SubmitReport, and SubmitReport
// never widens scope on its own.
package bounty

import (
	"context"
	"time"
)

// ScopeAsset is one asset line from a program's policy.
type ScopeAsset struct {
	AssetType             string `json:"asset_type"`
	AssetIdentifier       string `json:"asset_identifier"`
	EligibleForSubmission bool   `json:"eligible_for_submission"`
	EligibleForBounty     bool   `json:"eligible_for_bounty"`
	Instruction           string `json:"instruction,omitempty"`
	MaxSeverity           string `json:"max_severity,omitempty"`
}

// ProgramScope is a snapshot of one program's policy, split into what a
// tester is explicitly allowed and explicitly forbidden to touch. Treat
// Unclassified the same as OutOfScope: an asset this package could not
// confidently place must never be treated as in scope.
type ProgramScope struct {
	Platform      string       `json:"platform"`
	ProgramHandle string       `json:"program_handle"`
	InScope       []ScopeAsset `json:"in_scope"`
	OutOfScope    []ScopeAsset `json:"out_of_scope"`
	FetchedAt     time.Time    `json:"fetched_at"`
}

// ReportSubmission is the platform-agnostic shape of one vulnerability
// report to submit. VulnerabilityInformation is expected to already be
// rendered Markdown (report.SingleFindingMarkdown produces exactly this).
type ReportSubmission struct {
	ProgramHandle            string
	Title                    string
	VulnerabilityInformation string
	Severity                 string // "none" | "low" | "medium" | "high" | "critical"
	AssetIdentifier          string // the in-scope asset this report is about
	WeaknessID               *int   // platform-specific weakness/CWE id, optional
}

// SubmissionResult is what a platform hands back after accepting a report.
type SubmissionResult struct {
	ExternalID string // platform's report id, e.g. HackerOne report id
	URL        string // link to the report on the platform, if known
}

// Platform is implemented by each supported bug bounty platform client.
// FetchScope and SubmitReport must both respect the platform's own rate
// limits internally (see Client.wait in hackerone.go for the HackerOne
// implementation) so callers never need their own throttling.
type Platform interface {
	Name() string
	FetchScope(ctx context.Context, programHandle string) (ProgramScope, error)
	SubmitReport(ctx context.Context, sub ReportSubmission) (SubmissionResult, error)
}

// InScopeAsset reports whether identifier is covered by scope's eligible
// assets (exact match, or suffix match for a wildcard asset_identifier such
// as "*.example.com"), while a more specific exclusion always wins over a
// broader wildcard inclusion: a program that grants "*.example.com" but
// separately lists "internal.example.com" as out of scope (in OutOfScope,
// or as an ineligible entry even if it ended up in InScope) must never have
// that subdomain reported in scope just because it also matches the
// wildcard. Ties go to the exclusion, not the inclusion - when in doubt,
// this returns false.
func (s ProgramScope) InScopeAsset(identifier string) bool {
	includedSpecificity := -1
	excludedSpecificity := -1

	consider := func(a ScopeAsset) {
		spec := assetMatchSpecificity(a.AssetIdentifier, identifier)
		if spec < 0 {
			return
		}
		if a.EligibleForSubmission {
			if spec > includedSpecificity {
				includedSpecificity = spec
			}
			return
		}
		if spec > excludedSpecificity {
			excludedSpecificity = spec
		}
	}
	for _, a := range s.InScope {
		consider(a)
	}
	for _, a := range s.OutOfScope {
		consider(a)
	}

	if excludedSpecificity < 0 {
		return includedSpecificity >= 0
	}
	return includedSpecificity > excludedSpecificity
}

// assetMatchSpecificity reports how specifically pattern matches identifier:
// 2 for an exact match, 1 for a wildcard ("*.example.com") suffix match,
// -1 for no match at all. Used so an exact exclusion always outranks a
// wildcard inclusion regardless of which slice (InScope/OutOfScope) either
// ended up in.
func assetMatchSpecificity(pattern, identifier string) int {
	if pattern == identifier {
		return 2
	}
	if len(pattern) > 2 && pattern[0] == '*' && pattern[1] == '.' {
		suffix := pattern[1:] // ".example.com"
		if len(identifier) > len(suffix) && identifier[len(identifier)-len(suffix):] == suffix {
			return 1
		}
	}
	return -1
}

func matchAssetIdentifier(pattern, identifier string) bool {
	return assetMatchSpecificity(pattern, identifier) >= 0
}

package bounty

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// ToScopeInputs converts a program's in-scope, eligible assets into
// db.ScopeInput values ready for CompanyStore.AddScopeInputsChecked.
//
// Nothing in this function reads or writes OutOfScope: those assets are
// simply never converted, so the only way a bounty-program asset reaches
// ARTEX's company scope is by being eligible_for_submission in the
// program's own policy. Asset types this function does not recognize are
// mapped to the catch-all "keyword" scope kind rather than being guessed
// into "domain" or "ip", so a malformed or future HackerOne asset type can
// never silently widen a company's network/CIDR scope.
func ToScopeInputs(scope ProgramScope) []db.ScopeInput {
	out := make([]db.ScopeInput, 0, len(scope.InScope))
	for _, asset := range scope.InScope {
		if !asset.EligibleForSubmission || asset.AssetIdentifier == "" {
			continue
		}
		out = append(out, db.ScopeInput{
			Kind:  scopeKindForAssetType(asset.AssetType, asset.AssetIdentifier),
			Value: asset.AssetIdentifier,
		})
	}
	return out
}

// scopeKindForAssetType maps a HackerOne structured_scope asset_type to one
// of ARTEX's company-scope kinds ("domain" | "ip" | "cidr" | "keyword").
// "domain" additionally covers wildcard hostnames like "*.example.com",
// which ParseScopeInput normalizes to the registrable root domain.
func scopeKindForAssetType(assetType, identifier string) string {
	switch strings.ToUpper(strings.TrimSpace(assetType)) {
	case "URL", "WILDCARD", "HOSTNAME", "DOMAIN":
		return "domain"
	case "CIDR":
		return "cidr"
	case "IP_ADDRESS", "IP":
		return "ip"
	default:
		// Mobile app ids, source code repos, hardware, "OTHER", and any
		// asset type this client does not yet model land here: recorded as
		// a keyword so operators can see the program covers them, without
		// being misinterpreted as a network range or hostname ARTEX would
		// then start actively probing.
		return "keyword"
	}
}

// ScopeSummary renders a short human-readable summary of a program's scope,
// for logging/UI display before an operator approves importing it.
func ScopeSummary(scope ProgramScope) string {
	return fmt.Sprintf("%s program %q: %d in-scope asset(s) eligible for submission, %d out-of-scope/ineligible asset(s) excluded",
		scope.Platform, scope.ProgramHandle, len(scope.InScope), len(scope.OutOfScope))
}

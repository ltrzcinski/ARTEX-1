package bounty

import "testing"

func TestToScopeInputsOnlyConvertsEligibleAssets(t *testing.T) {
	scope := ProgramScope{
		InScope: []ScopeAsset{
			{AssetType: "URL", AssetIdentifier: "*.example.com", EligibleForSubmission: true},
			{AssetType: "CIDR", AssetIdentifier: "10.0.0.0/24", EligibleForSubmission: true},
			{AssetType: "ANDROID_APP_ID", AssetIdentifier: "com.example.app", EligibleForSubmission: true},
			// Present in InScope but not eligible for submission: must be skipped.
			{AssetType: "URL", AssetIdentifier: "staging.example.com", EligibleForSubmission: false},
		},
		OutOfScope: []ScopeAsset{
			{AssetType: "URL", AssetIdentifier: "payroll.example.com", EligibleForSubmission: false},
		},
	}

	inputs := ToScopeInputs(scope)
	if len(inputs) != 3 {
		t.Fatalf("expected 3 scope inputs (ineligible + out-of-scope excluded), got %d: %+v", len(inputs), inputs)
	}

	byValue := map[string]string{}
	for _, in := range inputs {
		byValue[in.Value] = in.Kind
	}
	if byValue["*.example.com"] != "domain" {
		t.Fatalf("expected *.example.com mapped to domain, got %q", byValue["*.example.com"])
	}
	if byValue["10.0.0.0/24"] != "cidr" {
		t.Fatalf("expected 10.0.0.0/24 mapped to cidr, got %q", byValue["10.0.0.0/24"])
	}
	if byValue["com.example.app"] != "keyword" {
		t.Fatalf("expected unrecognized asset type to fall back to keyword, got %q", byValue["com.example.app"])
	}
	if _, present := byValue["staging.example.com"]; present {
		t.Fatal("ineligible in-scope asset must not be converted")
	}
	if _, present := byValue["payroll.example.com"]; present {
		t.Fatal("out-of-scope asset must never be converted")
	}
}

func TestScopeKindForAssetType(t *testing.T) {
	cases := []struct {
		assetType string
		want      string
	}{
		{"URL", "domain"},
		{"url", "domain"},
		{"WILDCARD", "domain"},
		{"CIDR", "cidr"},
		{"IP_ADDRESS", "ip"},
		{"OTHER", "keyword"},
		{"", "keyword"},
	}
	for _, c := range cases {
		if got := scopeKindForAssetType(c.assetType, "x"); got != c.want {
			t.Errorf("scopeKindForAssetType(%q) = %q, want %q", c.assetType, got, c.want)
		}
	}
}

package db

import "testing"

func testBountyCredSetup(t *testing.T) (*DB, int64) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	compID, _, _, _, _, err := d.Companies().CreateCompanyWithScope(
		"Bounty Cred Test Corp", "", []ScopeInput{{Kind: "domain", Value: "bountycred.example.test"}}, "test", true)
	if err != nil {
		d.Close()
		t.Fatalf("create company: %v", err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM bounty_credentials WHERE company_id = $1`, compID)
		d.Exec(`DELETE FROM companies WHERE id = $1`, compID)
		d.Close()
	})
	return d, compID
}

func TestUpsertBountyCredentialRejectsIncompleteInput(t *testing.T) {
	d, compID := testBountyCredSetup(t)
	if _, err := d.UpsertBountyCredential(compID, BountyCredentialInput{}); err == nil {
		t.Fatal("expected error for empty input")
	}
	if _, err := d.UpsertBountyCredential(compID, BountyCredentialInput{
		Platform: "hackerone", ProgramHandle: "acme",
	}); err == nil {
		t.Fatal("expected error for missing api username/token")
	}
}

func TestUpsertBountyCredentialRoundTripsAndEncrypts(t *testing.T) {
	d, compID := testBountyCredSetup(t)

	c, err := d.UpsertBountyCredential(compID, BountyCredentialInput{
		Platform:      "HackerOne", // normalized to lowercase
		ProgramHandle: "acme",
		APIUsername:   "tester",
		APIToken:      "super-secret-token",
	})
	if err != nil {
		t.Fatalf("UpsertBountyCredential: %v", err)
	}
	if c.Platform != "hackerone" {
		t.Fatalf("expected platform normalized to lowercase, got %q", c.Platform)
	}
	if c.APIToken != "super-secret-token" {
		t.Fatalf("expected decrypted token back from upsert, got %q", c.APIToken)
	}

	// The raw column must never hold the plaintext token.
	var raw string
	if err := d.QueryRow(`SELECT api_token FROM bounty_credentials WHERE id = $1`, c.ID).Scan(&raw); err != nil {
		t.Fatalf("read raw column: %v", err)
	}
	if raw == "super-secret-token" {
		t.Fatal("token was stored in plaintext")
	}

	got, ok, err := d.BountyCredentialByHandle(compID, "hackerone", "acme")
	if err != nil {
		t.Fatalf("BountyCredentialByHandle: %v", err)
	}
	if !ok {
		t.Fatal("expected credential to be found")
	}
	if got.APIToken != "super-secret-token" {
		t.Fatalf("expected decrypted token, got %q", got.APIToken)
	}

	// Re-upsert the same (company, platform, program) overwrites in place.
	c2, err := d.UpsertBountyCredential(compID, BountyCredentialInput{
		Platform: "hackerone", ProgramHandle: "acme", APIUsername: "tester2", APIToken: "rotated-token",
	})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if c2.ID != c.ID {
		t.Fatalf("expected same row id on re-upsert, got %d vs %d", c2.ID, c.ID)
	}

	creds, err := d.BountyCredentials(compID)
	if err != nil {
		t.Fatalf("BountyCredentials: %v", err)
	}
	if len(creds) != 1 {
		t.Fatalf("expected exactly 1 credential after re-upsert, got %d", len(creds))
	}
	if creds[0].APIUsername != "tester2" || creds[0].APIToken != "rotated-token" {
		t.Fatalf("unexpected credential after rotation: %+v", creds[0])
	}

	if err := d.DeleteBountyCredential(compID, c.ID); err != nil {
		t.Fatalf("DeleteBountyCredential: %v", err)
	}
	if _, ok, err := d.BountyCredentialByHandle(compID, "hackerone", "acme"); err != nil || ok {
		t.Fatalf("expected credential to be gone after delete, ok=%v err=%v", ok, err)
	}
}

func TestBountyCredentialByHandleNotFound(t *testing.T) {
	d, compID := testBountyCredSetup(t)
	_, ok, err := d.BountyCredentialByHandle(compID, "hackerone", "does-not-exist")
	if err != nil {
		t.Fatalf("expected no error for missing credential, got %v", err)
	}
	if ok {
		t.Fatal("expected ok=false for missing credential")
	}
}

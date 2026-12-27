package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// BountyCredential is one company's saved access to a bug bounty platform
// program (HackerOne first). APIToken is encrypted at rest (see secrets.go,
// colBountyToken) and masked by the HTTP API the same way other secrets are;
// only server-side code calling BountyCredentials/BountyCredential gets it
// decrypted.
type BountyCredential struct {
	ID            int64     `json:"id"`
	CompanyID     int64     `json:"company_id"`
	Platform      string    `json:"platform"`
	ProgramHandle string    `json:"program_handle"`
	APIUsername   string    `json:"api_username"`
	APIToken      string    `json:"api_token"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// BountyCredentialInput validates and normalizes one upsert.
type BountyCredentialInput struct {
	Platform      string
	ProgramHandle string
	APIUsername   string
	APIToken      string
}

var ErrBountyCredentialInvalid = errors.New("bounty: platform, program handle, api username and api token are required")

func (in BountyCredentialInput) normalize() (BountyCredentialInput, error) {
	in.Platform = strings.ToLower(strings.TrimSpace(in.Platform))
	in.ProgramHandle = strings.TrimSpace(in.ProgramHandle)
	in.APIUsername = strings.TrimSpace(in.APIUsername)
	in.APIToken = strings.TrimSpace(in.APIToken)
	if in.Platform == "" || in.ProgramHandle == "" || in.APIUsername == "" || in.APIToken == "" {
		return in, ErrBountyCredentialInvalid
	}
	return in, nil
}

// UpsertBountyCredential inserts or updates one (company, platform, program)
// credential, overwriting the token in place rather than piling up rows.
func (d *DB) UpsertBountyCredential(companyID int64, in BountyCredentialInput) (BountyCredential, error) {
	in, err := in.normalize()
	if err != nil {
		return BountyCredential{}, err
	}
	token, err := sealSecret(colBountyToken, in.APIToken)
	if err != nil {
		return BountyCredential{}, err
	}
	var c BountyCredential
	err = d.QueryRowContext(context.Background(), `
		INSERT INTO bounty_credentials (company_id, platform, program_handle, api_username, api_token)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (company_id, platform, program_handle) DO UPDATE
		SET api_username = EXCLUDED.api_username,
		    api_token    = EXCLUDED.api_token,
		    updated_at   = now()
		RETURNING id, company_id, platform, program_handle, api_username, api_token, created_at, updated_at`,
		companyID, in.Platform, in.ProgramHandle, in.APIUsername, token).
		Scan(&c.ID, &c.CompanyID, &c.Platform, &c.ProgramHandle, &c.APIUsername, &c.APIToken, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return BountyCredential{}, err
	}
	c.APIToken = in.APIToken
	return c, nil
}

// BountyCredentials lists every saved credential for a company, decrypted.
func (d *DB) BountyCredentials(companyID int64) ([]BountyCredential, error) {
	rows, err := d.QueryContext(context.Background(), `
		SELECT id, company_id, platform, program_handle, api_username, api_token, created_at, updated_at
		FROM bounty_credentials WHERE company_id = $1 ORDER BY id`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BountyCredential
	for rows.Next() {
		var c BountyCredential
		if err := rows.Scan(&c.ID, &c.CompanyID, &c.Platform, &c.ProgramHandle, &c.APIUsername, &c.APIToken, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if c.APIToken, err = openSecret(colBountyToken, c.APIToken); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// BountyCredentialByHandle returns one company's saved credential for a
// platform + program handle, decrypted, or (BountyCredential{}, false, nil)
// when none is saved yet.
func (d *DB) BountyCredentialByHandle(companyID int64, platform, programHandle string) (BountyCredential, bool, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	programHandle = strings.TrimSpace(programHandle)
	var c BountyCredential
	err := d.QueryRowContext(context.Background(), `
		SELECT id, company_id, platform, program_handle, api_username, api_token, created_at, updated_at
		FROM bounty_credentials WHERE company_id = $1 AND platform = $2 AND program_handle = $3`,
		companyID, platform, programHandle).
		Scan(&c.ID, &c.CompanyID, &c.Platform, &c.ProgramHandle, &c.APIUsername, &c.APIToken, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BountyCredential{}, false, nil
		}
		return BountyCredential{}, false, err
	}
	if c.APIToken, err = openSecret(colBountyToken, c.APIToken); err != nil {
		return BountyCredential{}, false, err
	}
	return c, true, nil
}

// DeleteBountyCredential removes one credential; companyID scopes the
// delete so a stale request cannot cross companies.
func (d *DB) DeleteBountyCredential(companyID, id int64) error {
	_, err := d.Exec(`DELETE FROM bounty_credentials WHERE id = $1 AND company_id = $2`, id, companyID)
	return err
}

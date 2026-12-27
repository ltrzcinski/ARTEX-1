-- Per-company credentials for an external bug bounty platform (HackerOne
-- first; platform is free text so Bugcrowd/Intigriti can reuse this table
-- later without a migration). api_token is encrypted at rest the same way
-- llm_profiles.api_key is (see db/secrets.go, colBountyToken).
CREATE TABLE IF NOT EXISTS bounty_credentials (
    id             BIGSERIAL PRIMARY KEY,
    company_id     BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    platform       TEXT NOT NULL,
    program_handle TEXT NOT NULL,
    api_username   TEXT NOT NULL,
    api_token      TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, platform, program_handle)
);
CREATE INDEX IF NOT EXISTS idx_bounty_credentials_company ON bounty_credentials(company_id);

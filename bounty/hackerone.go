package bounty

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// HackerOneBaseURL is the default HackerOne REST API root.
const HackerOneBaseURL = "https://api.hackerone.com/v1"

// HackerOneClient talks to the HackerOne Program and Reports REST API using
// API token authentication (HTTP Basic: api username + api token, as issued
// under My Programs -> Program settings -> API Tokens).
//
// It implements Platform. Every call goes through do(), which serializes
// requests behind a minimal rate limiter and retries once on a 429 using the
// Retry-After header, so callers never need to throttle themselves.
type HackerOneClient struct {
	apiUsername string
	apiToken    string
	baseURL     string
	httpClient  *http.Client

	mu     sync.Mutex
	nextOK time.Time // earliest time the next request may fire
	minGap time.Duration
}

// HackerOneOption configures a HackerOneClient.
type HackerOneOption func(*HackerOneClient)

// WithHackerOneHTTPClient overrides the http.Client used for requests
// (tests use this to point at an httptest.Server).
func WithHackerOneHTTPClient(hc *http.Client) HackerOneOption {
	return func(c *HackerOneClient) { c.httpClient = hc }
}

// WithHackerOneBaseURL overrides the API root (tests use this to point at an
// httptest.Server instead of the real HackerOne API).
func WithHackerOneBaseURL(url string) HackerOneOption {
	return func(c *HackerOneClient) { c.baseURL = url }
}

// WithHackerOneMinGap sets the minimum spacing between two outgoing requests
// (default 1s, matched to HackerOne's documented per-token rate limit
// headroom - well under it, not at it).
func WithHackerOneMinGap(d time.Duration) HackerOneOption {
	return func(c *HackerOneClient) { c.minGap = d }
}

// NewHackerOneClient builds a client authenticated with a HackerOne API
// username + API token. Both are required; HackerOne rejects anonymous
// calls on every endpoint this client uses.
func NewHackerOneClient(apiUsername, apiToken string, opts ...HackerOneOption) (*HackerOneClient, error) {
	if apiUsername == "" || apiToken == "" {
		return nil, errors.New("bounty: hackerone api username and token are required")
	}
	c := &HackerOneClient{
		apiUsername: apiUsername,
		apiToken:    apiToken,
		baseURL:     HackerOneBaseURL,
		httpClient:  &http.Client{Timeout: 30 * time.Second},
		minGap:      time.Second,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// Name implements Platform.
func (c *HackerOneClient) Name() string { return "hackerone" }

// --- JSON:API wire types (unexported, scoped to this file) ---

type h1StructuredScopeAttrs struct {
	AssetType             string `json:"asset_type"`
	AssetIdentifier       string `json:"asset_identifier"`
	EligibleForSubmission bool   `json:"eligible_for_submission"`
	EligibleForBounty     bool   `json:"eligible_for_bounty"`
	Instruction           string `json:"instruction"`
	MaxSeverity           string `json:"max_severity"`
}

type h1Resource[A any] struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes A      `json:"attributes"`
}

type h1ListResponse[A any] struct {
	Data  []h1Resource[A] `json:"data"`
	Links struct {
		Next string `json:"next,omitempty"`
	} `json:"links"`
}

// h1SingleResponse wraps a JSON:API response whose top-level "data" is one
// resource object rather than an array (e.g. POST /v1/reports).
type h1SingleResponse[A any] struct {
	Data h1Resource[A] `json:"data"`
}

// FetchScope retrieves every structured scope entry for a program and splits
// it into InScope (eligible_for_submission == true) and OutOfScope
// (everything else, including anything the API's shape changes enough that
// this client can't confidently parse - fail closed, not open).
//
// GET /v1/me/programs/{handle}/structured_scopes, paginated via links.next.
func (c *HackerOneClient) FetchScope(ctx context.Context, programHandle string) (ProgramScope, error) {
	if programHandle == "" {
		return ProgramScope{}, errors.New("bounty: program handle is required")
	}

	out := ProgramScope{
		Platform:      c.Name(),
		ProgramHandle: programHandle,
		FetchedAt:     time.Now(),
	}

	url := fmt.Sprintf("%s/me/programs/%s/structured_scopes?page[size]=100", c.baseURL, programHandle)
	for url != "" {
		var page h1ListResponse[h1StructuredScopeAttrs]
		if err := c.do(ctx, http.MethodGet, url, nil, &page); err != nil {
			return ProgramScope{}, fmt.Errorf("bounty: fetch scope: %w", err)
		}
		for _, item := range page.Data {
			asset := ScopeAsset{
				AssetType:             item.Attributes.AssetType,
				AssetIdentifier:       item.Attributes.AssetIdentifier,
				EligibleForSubmission: item.Attributes.EligibleForSubmission,
				EligibleForBounty:     item.Attributes.EligibleForBounty,
				Instruction:           item.Attributes.Instruction,
				MaxSeverity:           item.Attributes.MaxSeverity,
			}
			if asset.EligibleForSubmission {
				out.InScope = append(out.InScope, asset)
			} else {
				out.OutOfScope = append(out.OutOfScope, asset)
			}
		}
		url = page.Links.Next
	}
	return out, nil
}

type h1ReportCreateAttrs struct {
	Title                    string `json:"title"`
	VulnerabilityInformation string `json:"vulnerability_information"`
	ImpactDescription        string `json:"impact"`
	SeverityRating           string `json:"severity_rating,omitempty"`
}

type h1ReportCreateRequest struct {
	Data struct {
		Type          string              `json:"type"`
		Attributes    h1ReportCreateAttrs `json:"attributes"`
		Relationships map[string]any      `json:"relationships,omitempty"`
	} `json:"data"`
}

type h1ReportAttrs struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// SubmitReport creates a new report on HackerOne via the Reports API
// (POST /v1/reports). It does not consult or mutate scope: callers must
// have already confirmed sub.AssetIdentifier is in scope (e.g. with
// ProgramScope.InScopeAsset) before calling this - SubmitReport trusts its
// caller on scope the same way the HackerOne API itself does.
func (c *HackerOneClient) SubmitReport(ctx context.Context, sub ReportSubmission) (SubmissionResult, error) {
	if sub.ProgramHandle == "" {
		return SubmissionResult{}, errors.New("bounty: program handle is required")
	}
	if sub.Title == "" || sub.VulnerabilityInformation == "" {
		return SubmissionResult{}, errors.New("bounty: title and vulnerability_information are required")
	}

	var req h1ReportCreateRequest
	req.Data.Type = "report"
	req.Data.Attributes = h1ReportCreateAttrs{
		Title:                    sub.Title,
		VulnerabilityInformation: sub.VulnerabilityInformation,
		SeverityRating:           sub.Severity,
	}
	req.Data.Relationships = map[string]any{
		"program": map[string]any{
			"data": map[string]any{"type": "program", "id": sub.ProgramHandle},
		},
	}
	if sub.WeaknessID != nil {
		req.Data.Relationships["weakness"] = map[string]any{
			"data": map[string]any{"type": "weakness", "id": strconv.Itoa(*sub.WeaknessID)},
		}
	}

	var resp h1SingleResponse[h1ReportAttrs]
	url := c.baseURL + "/reports"
	if err := c.do(ctx, http.MethodPost, url, req, &resp); err != nil {
		return SubmissionResult{}, fmt.Errorf("bounty: submit report: %w", err)
	}
	return SubmissionResult{ExternalID: resp.Data.ID, URL: resp.Data.Attributes.URL}, nil
}

// do issues one authenticated JSON:API request, pacing calls at least
// minGap apart and retrying exactly once on HTTP 429 honoring Retry-After.
func (c *HackerOneClient) do(ctx context.Context, method, url string, body, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}

		var bodyReader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("marshal request: %w", err)
			}
			bodyReader = bytes.NewReader(b)
		}

		req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
		if err != nil {
			return err
		}
		req.SetBasicAuth(c.apiUsername, c.apiToken)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("request: %w", err)
		}
		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("read response: %w", readErr)
		}

		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			c.holdFor(retryAfter(resp.Header.Get("Retry-After")))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("hackerone api: %s %s -> %d: %s", method, url, resp.StatusCode, truncate(respBody, 500))
		}
		if out != nil && len(respBody) > 0 {
			if err := json.Unmarshal(respBody, out); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
		}
		return nil
	}
	return errors.New("hackerone api: exhausted retries after rate limiting")
}

func (c *HackerOneClient) wait(ctx context.Context) error {
	c.mu.Lock()
	wait := time.Until(c.nextOK)
	c.nextOK = time.Now().Add(c.minGap)
	if wait < 0 {
		c.nextOK = time.Now().Add(c.minGap)
		wait = 0
	}
	c.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *HackerOneClient) holdFor(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until := time.Now().Add(d)
	if until.After(c.nextOK) {
		c.nextOK = until
	}
}

func retryAfter(header string) time.Duration {
	if header == "" {
		return 5 * time.Second
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > 60*time.Second {
			return 60 * time.Second
		}
		return d
	}
	return 5 * time.Second
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "...(truncated)"
}

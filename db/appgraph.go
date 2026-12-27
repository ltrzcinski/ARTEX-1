package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// =====================================================================
// Application Intelligence graph
// =====================================================================
//
// AppGraphStore models a target application's architecture as a generic,
// typed node/edge graph (app_graph_nodes / app_graph_edges), complementing
// the flat per-asset table in assets.go. Where an Asset row answers "what
// did we observe at this address", an AppGraphNode answers "what role does
// this thing play in the application" (a Module, a Role, a Tenant, a
// Workflow, ...) and AppGraphEdge records real dependencies between those
// things (CALLS, READS, AUTHORIZES, BELONGS_TO, ...).
//
// The graph is intentionally additive: nothing here changes assets.go or
// any existing table, and ingestion tools populate it from the same sources
// workers already use (OpenAPI/Swagger specs, GraphQL introspection, HAR /
// traffic.AccessExchange replay logs, source-derived surfaces, k8s/OIDC
// config, OpenTelemetry traces). See docs/ARCHITECTURE.md for the full
// rationale.

// Application Intelligence node kinds. Keep in sync with
// ValidAppGraphNodeKind below.
const (
	AppGraphNodeApplication  = "application"
	AppGraphNodeModule       = "module"
	AppGraphNodeFrontend     = "frontend"
	AppGraphNodeAPI          = "api"
	AppGraphNodeEndpoint     = "endpoint"
	AppGraphNodeMicroservice = "microservice"
	AppGraphNodeDatabase     = "database"
	AppGraphNodeTable        = "table"
	AppGraphNodeEntity       = "entity"
	AppGraphNodeRole         = "role"
	AppGraphNodePermission   = "permission"
	AppGraphNodeTenant       = "tenant"
	AppGraphNodeWorkflow     = "workflow"
	AppGraphNodeQueue        = "queue"
	AppGraphNodeIntegration  = "integration"
	AppGraphNodeSecret       = "secret"
)

// Application Intelligence edge kinds. Keep in sync with
// ValidAppGraphEdgeKind below.
const (
	AppGraphEdgeCalls      = "calls"
	AppGraphEdgeReads      = "reads"
	AppGraphEdgeWrites     = "writes"
	AppGraphEdgePublishes  = "publishes"
	AppGraphEdgeConsumes   = "consumes"
	AppGraphEdgeAuthorizes = "authorizes"
	AppGraphEdgeOwns       = "owns"
	AppGraphEdgeBelongsTo  = "belongs_to"
	AppGraphEdgeInvokes    = "invokes"
	AppGraphEdgeDependsOn  = "depends_on"
)

// Node confidence levels, mirroring how sure the ingestor is about an
// observation (e.g. an OpenAPI spec is "reported" by the vendor, a replayed
// request is "observed" first-hand, a dependency inferred from naming
// conventions is "inferred").
const (
	AppGraphObserved = "observed"
	AppGraphInferred  = "inferred"
	AppGraphReported  = "reported"
)

// ValidAppGraphNodeKind reports whether k is a known node kind.
func ValidAppGraphNodeKind(k string) bool {
	switch k {
	case AppGraphNodeApplication, AppGraphNodeModule, AppGraphNodeFrontend,
		AppGraphNodeAPI, AppGraphNodeEndpoint, AppGraphNodeMicroservice,
		AppGraphNodeDatabase, AppGraphNodeTable, AppGraphNodeEntity,
		AppGraphNodeRole, AppGraphNodePermission, AppGraphNodeTenant,
		AppGraphNodeWorkflow, AppGraphNodeQueue, AppGraphNodeIntegration,
		AppGraphNodeSecret:
		return true
	default:
		return false
	}
}

// ValidAppGraphEdgeKind reports whether k is a known edge kind.
func ValidAppGraphEdgeKind(k string) bool {
	switch k {
	case AppGraphEdgeCalls, AppGraphEdgeReads, AppGraphEdgeWrites,
		AppGraphEdgePublishes, AppGraphEdgeConsumes, AppGraphEdgeAuthorizes,
		AppGraphEdgeOwns, AppGraphEdgeBelongsTo, AppGraphEdgeInvokes,
		AppGraphEdgeDependsOn:
		return true
	default:
		return false
	}
}

// ValidAppGraphConfidence reports whether c is a known confidence level.
func ValidAppGraphConfidence(c string) bool {
	switch c {
	case AppGraphObserved, AppGraphInferred, AppGraphReported:
		return true
	default:
		return false
	}
}

// AppGraphNode is a row in app_graph_nodes.
type AppGraphNode struct {
	ID         int64          `json:"id"`
	CompanyID  *int64         `json:"company_id,omitempty"`
	TaskID     *int64         `json:"task_id,omitempty"`
	Kind       string         `json:"kind"`
	Key        string         `json:"key"`
	Label      string         `json:"label,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
	Source     string         `json:"source,omitempty"`
	Confidence string         `json:"confidence"`
	FirstSeen  time.Time      `json:"first_seen"`
	LastSeen   time.Time      `json:"last_seen"`
}

// AppGraphEdge is a row in app_graph_edges.
type AppGraphEdge struct {
	ID        int64          `json:"id"`
	CompanyID *int64         `json:"company_id,omitempty"`
	SrcID     int64          `json:"src_id"`
	DstID     int64          `json:"dst_id"`
	Kind      string         `json:"kind"`
	Attrs     map[string]any `json:"attrs,omitempty"`
	Source    string         `json:"source,omitempty"`
	FirstSeen time.Time      `json:"first_seen"`
	LastSeen  time.Time      `json:"last_seen"`
}

// UpsertNodeReq describes one node observation to merge into the graph.
type UpsertNodeReq struct {
	CompanyID  *int64
	TaskID     *int64
	Kind       string
	Key        string // stable business key within (company_id, kind)
	Label      string
	Attrs      map[string]any
	Source     string
	Confidence string // defaults to AppGraphObserved
}

// UpsertEdgeReq describes one edge observation to merge into the graph.
// SrcID/DstID must already exist (from a prior UpsertNode call).
type UpsertEdgeReq struct {
	CompanyID *int64
	SrcID     int64
	DstID     int64
	Kind      string
	Attrs     map[string]any
	Source    string
}

// AppGraphStore operates on app_graph_nodes / app_graph_edges.
type AppGraphStore struct {
	db *DB
	tx *sql.Tx
}

// AppGraph returns the application graph store.
func (d *DB) AppGraph() *AppGraphStore {
	return &AppGraphStore{db: d}
}

// WithTx returns a store that writes on tx and does not commit it.
func (s *AppGraphStore) WithTx(tx *sql.Tx) *AppGraphStore {
	if s == nil {
		return nil
	}
	cp := *s
	cp.tx = tx
	return &cp
}

func (s *AppGraphStore) querier() interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
} {
	if s.tx != nil {
		return s.tx
	}
	return s.db.DB
}

// UpsertNode inserts or refreshes one node, keyed on (company_id, kind, key).
// A repeat observation merges Attrs (new keys win) and bumps last_seen
// instead of creating a duplicate row.
func (s *AppGraphStore) UpsertNode(ctx context.Context, req UpsertNodeReq) (int64, error) {
	if !ValidAppGraphNodeKind(req.Kind) {
		return 0, fmt.Errorf("appgraph: invalid node kind %q", req.Kind)
	}
	if req.Key == "" {
		return 0, errors.New("appgraph: node key is required")
	}
	confidence := req.Confidence
	if confidence == "" {
		confidence = AppGraphObserved
	}
	if !ValidAppGraphConfidence(confidence) {
		return 0, fmt.Errorf("appgraph: invalid confidence %q", confidence)
	}
	attrsJSON, err := json.Marshal(nonNilMap(req.Attrs))
	if err != nil {
		return 0, fmt.Errorf("appgraph: marshal attrs: %w", err)
	}

	const q = `
INSERT INTO app_graph_nodes (company_id, task_id, kind, key, label, attrs, source, confidence)
VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6::jsonb, NULLIF($7, ''), $8)
ON CONFLICT (company_id, kind, key) DO UPDATE SET
    label      = COALESCE(NULLIF(EXCLUDED.label, ''), app_graph_nodes.label),
    attrs      = app_graph_nodes.attrs || EXCLUDED.attrs,
    source     = COALESCE(NULLIF(EXCLUDED.source, ''), app_graph_nodes.source),
    confidence = EXCLUDED.confidence,
    task_id    = COALESCE(EXCLUDED.task_id, app_graph_nodes.task_id),
    last_seen  = now()
RETURNING id`

	var id int64
	err = s.querier().QueryRowContext(ctx, q,
		req.CompanyID, req.TaskID, req.Kind, req.Key, req.Label, attrsJSON, req.Source, confidence,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("appgraph: upsert node: %w", err)
	}
	return id, nil
}

// UpsertEdge inserts or refreshes one edge, keyed on (src_id, dst_id, kind).
func (s *AppGraphStore) UpsertEdge(ctx context.Context, req UpsertEdgeReq) (int64, error) {
	if !ValidAppGraphEdgeKind(req.Kind) {
		return 0, fmt.Errorf("appgraph: invalid edge kind %q", req.Kind)
	}
	if req.SrcID <= 0 || req.DstID <= 0 {
		return 0, errors.New("appgraph: src_id and dst_id are required")
	}
	attrsJSON, err := json.Marshal(nonNilMap(req.Attrs))
	if err != nil {
		return 0, fmt.Errorf("appgraph: marshal attrs: %w", err)
	}

	const q = `
INSERT INTO app_graph_edges (company_id, src_id, dst_id, kind, attrs, source)
VALUES ($1, $2, $3, $4, $5::jsonb, NULLIF($6, ''))
ON CONFLICT (src_id, dst_id, kind) DO UPDATE SET
    attrs     = app_graph_edges.attrs || EXCLUDED.attrs,
    source    = COALESCE(NULLIF(EXCLUDED.source, ''), app_graph_edges.source),
    last_seen = now()
RETURNING id`

	var id int64
	err = s.querier().QueryRowContext(ctx, q,
		req.CompanyID, req.SrcID, req.DstID, req.Kind, attrsJSON, req.Source,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("appgraph: upsert edge: %w", err)
	}
	return id, nil
}

// NodesByKind returns every node of a given kind for a company, most
// recently seen first.
func (s *AppGraphStore) NodesByKind(ctx context.Context, companyID int64, kind string) ([]AppGraphNode, error) {
	const q = `
SELECT id, company_id, task_id, kind, key, COALESCE(label, ''), attrs, COALESCE(source, ''),
       confidence, first_seen, last_seen
FROM app_graph_nodes
WHERE company_id = $1 AND kind = $2
ORDER BY last_seen DESC`

	rows, err := s.querier().QueryContext(ctx, q, companyID, kind)
	if err != nil {
		return nil, fmt.Errorf("appgraph: nodes by kind: %w", err)
	}
	defer rows.Close()

	var out []AppGraphNode
	for rows.Next() {
		var n AppGraphNode
		var attrsRaw []byte
		if err := rows.Scan(&n.ID, &n.CompanyID, &n.TaskID, &n.Kind, &n.Key, &n.Label,
			&attrsRaw, &n.Source, &n.Confidence, &n.FirstSeen, &n.LastSeen); err != nil {
			return nil, fmt.Errorf("appgraph: scan node: %w", err)
		}
		if len(attrsRaw) > 0 {
			if err := json.Unmarshal(attrsRaw, &n.Attrs); err != nil {
				return nil, fmt.Errorf("appgraph: unmarshal attrs: %w", err)
			}
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// EdgesFrom returns every outgoing edge of srcID, optionally filtered by kind
// (empty kind = all kinds).
func (s *AppGraphStore) EdgesFrom(ctx context.Context, srcID int64, kind string) ([]AppGraphEdge, error) {
	const q = `
SELECT id, company_id, src_id, dst_id, kind, attrs, COALESCE(source, ''), first_seen, last_seen
FROM app_graph_edges
WHERE src_id = $1 AND ($2 = '' OR kind = $2)
ORDER BY last_seen DESC`

	rows, err := s.querier().QueryContext(ctx, q, srcID, kind)
	if err != nil {
		return nil, fmt.Errorf("appgraph: edges from: %w", err)
	}
	defer rows.Close()

	var out []AppGraphEdge
	for rows.Next() {
		var e AppGraphEdge
		var attrsRaw []byte
		if err := rows.Scan(&e.ID, &e.CompanyID, &e.SrcID, &e.DstID, &e.Kind,
			&attrsRaw, &e.Source, &e.FirstSeen, &e.LastSeen); err != nil {
			return nil, fmt.Errorf("appgraph: scan edge: %w", err)
		}
		if len(attrsRaw) > 0 {
			if err := json.Unmarshal(attrsRaw, &e.Attrs); err != nil {
				return nil, fmt.Errorf("appgraph: unmarshal attrs: %w", err)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Overview summarizes a company's application graph as a kind -> count map,
// for a quick "how much of this application do we understand" read, e.g.
// from a chat tool.
func (s *AppGraphStore) Overview(ctx context.Context, companyID int64) (map[string]int, error) {
	const q = `
SELECT kind, count(*)
FROM app_graph_nodes
WHERE company_id = $1
GROUP BY kind`

	rows, err := s.querier().QueryContext(ctx, q, companyID)
	if err != nil {
		return nil, fmt.Errorf("appgraph: overview: %w", err)
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, fmt.Errorf("appgraph: scan overview: %w", err)
		}
		out[kind] = n
	}
	return out, rows.Err()
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

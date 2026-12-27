# ARTEX Enterprise SaaS Security Extension — roadmap & status

This tracks the extension plan for scaling ARTEX to large multi-tenant SaaS
targets (email, social, banking-grade applications), plus the bug bounty
platform integration and guided-research UX requested alongside it. It is
meant to be read together with the architecture notes in
`docs/ARCHITECTURE.md`.

The plan is organized the same way it was originally scoped: as additive
extensions to the existing ARTEX architecture (planner/workers, asset graph,
traffic proxy, evidence store, egress governor, coverage ledger), not a
rewrite.

## Status

| # | Area | Status | Where |
|---|---|---|---|
| 1 | Application Intelligence Engine (typed app graph: modules, APIs, roles, tenants, workflows, integrations, ...) | **Started** — core node/edge store shipped | `db/appgraph.go`, `db/migrations/0051_app_graph.sql` |
| 2 | Distributed Reconnaissance Engine (Global Agent -> Domain Agents -> workers, persistent scheduler) | Not started | planned: `agent/domain_planner.go`, task-queue concurrency keys |
| 3 | Identity & Authorization Testing Engine (Authorization Matrix, tenant isolation, BOPLA) | **Already strong** (existing `agent/auth_matrix.go`) | gap: durable matrix + tenant isolation tool, planned: `agent/tenant_isolation.go` |
| 4 | Business Logic & Workflow Testing Engine (stage-skip, race/TOCTOU, idempotency) | Not started | planned: `agent/workflow_sequence.go` |
| 5 | Continuous Application Discovery (architecture diffing, targeted retest) | Not started | planned: `db/appgraph_diff.go` + new scheduler trigger |
| 6 | Distributed Evidence & Knowledge Engine (dedup, correlation, confidence scoring, object storage) | Partial (local evidence store + knowledge base already exist) | planned: `evidence/s3store.go`, confidence scoring |
| 7 | Enterprise Scale & Resource Management (autoscaling, partitioning, domain budgets) | Partial (OTel, sandboxing, checkpointing already exist) | planned: `server/autoscale.go`, partition migrations |
| 8 | Bug bounty platform integration (HackerOne first) | **Shipped (first cut)** | `bounty/` package, `skills/hackerone/SKILL.md` |
| 9 | Guided vulnerability-research wizard (step-by-step UX through scoping -> discovery -> testing -> evidence -> report/submission) | Planned (requested, not yet started) | `web/` (new wizard flow) |
| 10 | Graphical schema representation of a research run (visualize the application/attack graph and the wizard's own step graph) | Planned (requested, not yet started) | `web/` (graph view), reusing `db/appgraph.go` as its data source once built out |

## What shipped in this pass

- **`db/appgraph.go`** — a generic, typed node/edge graph (`app_graph_nodes` /
  `app_graph_edges`) modeling Application/Module/Frontend/API/Endpoint/
  Microservice/Database/Table/Entity/Role/Permission/Tenant/Workflow/Queue/
  Integration/Secret nodes and CALLS/READS/WRITES/PUBLISHES/CONSUMES/
  AUTHORIZES/OWNS/BELONGS_TO/INVOKES/DEPENDS_ON edges, additive to the
  existing flat `assets` table. This is the plan's own recommended starting
  point ("Application Graph before more agents") — everything in items 2, 4,
  5, and parts of 3 (tenant isolation, BOPLA) depends on this graph existing,
  so it was built first.
- **`bounty/` package** — a native Go client for HackerOne's Program and
  Reports REST API (`bounty/hackerone.go`), a platform-agnostic
  `Platform`/`ProgramScope`/`ReportSubmission` interface so Bugcrowd/Intigriti
  can implement the same shape later, and `bounty/scope.go` mapping a
  program's *eligible* in-scope assets (and only those) into ARTEX's existing
  `db.ScopeInput`/company-scope model. Out-of-scope and ineligible assets are
  never imported. Submission reuses the existing `db.FindingReport*` state
  machine and `report.SingleFindingMarkdown` renderer rather than inventing a
  parallel one.
- **`skills/hackerone/SKILL.md`** — operator/LLM-facing policy: when scope
  import needs explicit approval, what must be true before a report is
  submitted, and how rate limiting is already handled for you.

## Explicitly NOT done yet (do not assume otherwise)

- The `bounty/` package is **not wired into the HTTP API or UI** yet (no
  `server/sync_bounty.go`, no `/api/sync/hackerone/*` routes, no web page).
  It is usable today from Go code (e.g. a one-off script or a new agent
  tool), but an operator cannot yet click a button in the ARTEX UI to pull a
  HackerOne program's scope or submit a report. That wiring is the very next
  step, following the `server/sync_scopesentry.go` pattern already in the
  codebase.
- No Go toolchain was available in the environment this was written in, so
  **none of this was compiled or run** — only written against this repo's
  actual existing signatures and conventions, read directly from source. Run
  `go build ./... && go test ./db/... ./bounty/...` (the `db` tests need a
  reachable Postgres; `SkipPGUnavailable` will skip them otherwise, `bounty`
  tests are self-contained with `httptest`) before relying on this in
  production, and expect to fix any small signature mismatches this review
  missed.
- Items 2, 4, 5, 6 (object storage), 7 are still just gaps identified, not
  built.
- The guided research wizard (item 9) and its graphical schema view (item
  10) are **recorded here per your request but intentionally not started**
  — you asked for them to come after the rest of the extension work, and for
  the schema visualization to be added to both the wizard and to "badanie"
  (the research/investigation view). When that work starts, the natural data
  source for the graphical view is `db.AppGraph().Overview/NodesByKind/
  EdgesFrom` (item 1) rendered as a node-link diagram, with the wizard's own
  step sequence drawn as a second, simpler linear graph layered on top.

## Suggested build order from here

1. Wire `bounty/` into `server/` + a minimal UI page (closes the loop on
   item 8, mirrors `sync_scopesentry.go`).
2. `agent/tenant_isolation.go` (item 3's gap) — highest-value next step per
   the original plan's own "Authorization/Tenant Isolation as an independent
   engine" recommendation, and the most natural showcase for the new app
   graph's `Tenant`/`BELONGS_TO` nodes/edges.
3. Ingestion tools that populate the app graph from OpenAPI/GraphQL
   introspection/HAR (item 1 continued) — without real ingestion the graph
   stays empty no matter how good the store is.
4. The guided wizard (item 9) and graph visualization (item 10), once there
   is enough real app-graph and finding data for the visualization to be
   worth looking at.
5. Items 2, 4, 5, 6, 7 in the priority order the original plan gave:
   Application Intelligence -> SaaS Security Testing -> Distributed
   Intelligence -> Continuous Security -> Enterprise Infrastructure.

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
| 8 | Bug bounty platform integration (HackerOne first) | **Shipped**, incl. server + UI | `bounty/`, `server/sync_bounty.go`, `web/.../function/bounty/page.tsx`, `skills/hackerone/SKILL.md` |
| 9 | Guided vulnerability-research wizard (step-by-step UX through scoping -> discovery -> testing -> evidence -> report/submission) | **Shipped (first cut)** — interview-style intake -> auto-built scope + goal -> launch -> live graph | `web/.../function/wizard/page.tsx` |
| 10 | Graphical schema representation of a research run (visualize the application/attack graph and the wizard's own step graph) | **Shipped for the live-run view** (reuses the existing exploration-graph component, embedded in the wizard's last step) | `web/src/components/exploration-graph.tsx` (pre-existing, React Flow); not yet reused for `db/appgraph.go`'s own graph |
| 3 (gap) | TenantIsolation agent tool | **Shipped** | `agent/tenant_isolation.go` |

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

- The wizard (item 9) does not add a "Submit to HackerOne" button into the
  live run itself, and the bounty page (item 8) still has no action button
  inside the findings table (`findings-table.tsx`) — both still point the
  operator at the Findings page's own report-state menu.
- The wizard's live graph (item 10) is the task's **exploration graph**
  (goal/intent/fact/finding/digest) via the pre-existing
  `exploration-graph.tsx` component — it does not yet visualize
  `db/appgraph.go`'s own Application Intelligence graph (item 1), because
  nothing populates that graph with real data yet (see next point).
- Items 2, 4, 5, 6 (object storage), 7 are still just gaps identified, not
  built. Item 1 has a store but no ingestion tool feeding it yet, so it
  holds no data in a real deployment.
- Everything in this repo (Go backend and the `web/` frontend) has now been
  built and tested with real toolchains in this environment (Go 1.27.5,
  Node 26.13.0/npm 11.20.0) — `go build ./...`, `go vet ./...`, the
  package-specific `go test` runs, `npx tsc --noEmit`, `npx biome
  check/lint`, and a full `npm run build` all passed. This removes the
  earlier "none of this was compiled" caveat from this doc's first pass.

## Suggested build order from here

1. Wire a "Submit to HackerOne" action into `findings-table.tsx` directly
   (closes the loop item 8's own TODO left it with).
2. Ingestion tools that populate the Application Intelligence graph from
   OpenAPI/GraphQL introspection/HAR (item 1 continued) — without real
   ingestion the graph stays empty no matter how good the store is; once it
   has data, extend the wizard's live view (item 10) to show it alongside
   the exploration graph.
3. Items 2, 4, 5, 6, 7 in the priority order the original plan gave:
   Application Intelligence -> SaaS Security Testing -> Distributed
   Intelligence -> Continuous Security -> Enterprise Infrastructure.

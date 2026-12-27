-- Application Intelligence Engine: a generic node/edge graph that models a
-- target application's architecture (modules, services, data stores, roles,
-- tenants, workflows, integrations, ...) rather than just its flat list of
-- reachable assets. See db/appgraph.go for the Go API.
--
-- The schema is deliberately generic (kind + jsonb attrs) rather than one
-- column per node type, matching how assets.Extra already absorbs
-- variability on the assets table. New node/edge kinds can be added without
-- a migration; ValidAppGraphNodeKind/ValidAppGraphEdgeKind in Go gate which
-- kinds are accepted on write.
CREATE TABLE IF NOT EXISTS app_graph_nodes (
    id          BIGSERIAL PRIMARY KEY,
    company_id  BIGINT REFERENCES companies(id) ON DELETE CASCADE,
    task_id     BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    kind        TEXT NOT NULL,
    -- Stable business key within (company_id, kind), e.g. an endpoint's
    -- "METHOD /path" or a tenant's external id. Used to upsert instead of
    -- duplicating a node every time it is re-observed.
    key         TEXT NOT NULL,
    label       TEXT,
    attrs       JSONB NOT NULL DEFAULT '{}'::jsonb,
    source      TEXT,
    confidence  TEXT NOT NULL DEFAULT 'observed' CHECK (confidence IN ('observed','inferred','reported')),
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, kind, key)
);
CREATE INDEX IF NOT EXISTS idx_app_graph_nodes_company_kind ON app_graph_nodes(company_id, kind);
CREATE INDEX IF NOT EXISTS idx_app_graph_nodes_task ON app_graph_nodes(task_id);

CREATE TABLE IF NOT EXISTS app_graph_edges (
    id          BIGSERIAL PRIMARY KEY,
    company_id  BIGINT REFERENCES companies(id) ON DELETE CASCADE,
    src_id      BIGINT NOT NULL REFERENCES app_graph_nodes(id) ON DELETE CASCADE,
    dst_id      BIGINT NOT NULL REFERENCES app_graph_nodes(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    attrs       JSONB NOT NULL DEFAULT '{}'::jsonb,
    source      TEXT,
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (src_id, dst_id, kind)
);
CREATE INDEX IF NOT EXISTS idx_app_graph_edges_company ON app_graph_edges(company_id);
CREATE INDEX IF NOT EXISTS idx_app_graph_edges_src ON app_graph_edges(src_id);
CREATE INDEX IF NOT EXISTS idx_app_graph_edges_dst ON app_graph_edges(dst_id);

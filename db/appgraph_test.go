package db

import (
	"context"
	"testing"
)

func testAppGraphSetup(t *testing.T) (*DB, *AppGraphStore, int64) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	compID, _, _, _, _, err := d.Companies().CreateCompanyWithScope(
		"AppGraph Test Corp", "", []ScopeInput{{Kind: "domain", Value: "appgraph.example.test"}}, "test", true)
	if err != nil {
		d.Close()
		t.Fatalf("create company: %v", err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM app_graph_edges WHERE company_id = $1`, compID)
		d.Exec(`DELETE FROM app_graph_nodes WHERE company_id = $1`, compID)
		d.Exec(`DELETE FROM companies WHERE id = $1`, compID)
		d.Close()
	})
	return d, d.AppGraph(), compID
}

func TestAppGraphUpsertNodeRejectsUnknownKind(t *testing.T) {
	_, ag, compID := testAppGraphSetup(t)
	_, err := ag.UpsertNode(context.Background(), UpsertNodeReq{
		CompanyID: &compID, Kind: "not-a-real-kind", Key: "x",
	})
	if err == nil {
		t.Fatal("expected error for unknown node kind")
	}
}

func TestAppGraphUpsertNodeRequiresKey(t *testing.T) {
	_, ag, compID := testAppGraphSetup(t)
	_, err := ag.UpsertNode(context.Background(), UpsertNodeReq{
		CompanyID: &compID, Kind: AppGraphNodeModule, Key: "",
	})
	if err == nil {
		t.Fatal("expected error for empty key")
	}
}

func TestAppGraphUpsertNodeDedupsOnKey(t *testing.T) {
	_, ag, compID := testAppGraphSetup(t)
	ctx := context.Background()

	id1, err := ag.UpsertNode(ctx, UpsertNodeReq{
		CompanyID: &compID, Kind: AppGraphNodeModule, Key: "billing",
		Label: "Billing", Attrs: map[string]any{"owner": "team-payments"},
		Source: "manual",
	})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if id1 == 0 {
		t.Fatal("expected non-zero id")
	}

	id2, err := ag.UpsertNode(ctx, UpsertNodeReq{
		CompanyID: &compID, Kind: AppGraphNodeModule, Key: "billing",
		Attrs: map[string]any{"criticality": "high"}, Source: "openapi",
	})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if id2 != id1 {
		t.Fatalf("expected dedup on (company_id, kind, key), got new id %d vs %d", id2, id1)
	}

	nodes, err := ag.NodesByKind(ctx, compID, AppGraphNodeModule)
	if err != nil {
		t.Fatalf("NodesByKind: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected exactly 1 module node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.Label != "Billing" {
		t.Fatalf("expected label to survive merge (not overwritten by empty), got %q", n.Label)
	}
	if n.Attrs["owner"] != "team-payments" || n.Attrs["criticality"] != "high" {
		t.Fatalf("expected attrs to merge across upserts, got %+v", n.Attrs)
	}
}

func TestAppGraphUpsertEdgeAndOverview(t *testing.T) {
	_, ag, compID := testAppGraphSetup(t)
	ctx := context.Background()

	endpointID, err := ag.UpsertNode(ctx, UpsertNodeReq{
		CompanyID: &compID, Kind: AppGraphNodeEndpoint, Key: "POST /invoices",
	})
	if err != nil {
		t.Fatalf("upsert endpoint: %v", err)
	}
	roleID, err := ag.UpsertNode(ctx, UpsertNodeReq{
		CompanyID: &compID, Kind: AppGraphNodeRole, Key: "billing-manager",
	})
	if err != nil {
		t.Fatalf("upsert role: %v", err)
	}

	if _, err := ag.UpsertEdge(ctx, UpsertEdgeReq{
		CompanyID: &compID, SrcID: roleID, DstID: endpointID, Kind: AppGraphEdgeAuthorizes,
	}); err != nil {
		t.Fatalf("upsert edge: %v", err)
	}

	edges, err := ag.EdgesFrom(ctx, roleID, "")
	if err != nil {
		t.Fatalf("EdgesFrom: %v", err)
	}
	if len(edges) != 1 || edges[0].Kind != AppGraphEdgeAuthorizes || edges[0].DstID != endpointID {
		t.Fatalf("unexpected edges: %+v", edges)
	}

	overview, err := ag.Overview(ctx, compID)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if overview[AppGraphNodeEndpoint] != 1 || overview[AppGraphNodeRole] != 1 {
		t.Fatalf("unexpected overview: %+v", overview)
	}
}

func TestAppGraphUpsertEdgeRejectsUnknownKind(t *testing.T) {
	_, ag, compID := testAppGraphSetup(t)
	ctx := context.Background()
	a, err := ag.UpsertNode(ctx, UpsertNodeReq{CompanyID: &compID, Kind: AppGraphNodeTenant, Key: "tenant-a"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	b, err := ag.UpsertNode(ctx, UpsertNodeReq{CompanyID: &compID, Kind: AppGraphNodeTenant, Key: "tenant-b"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	if _, err := ag.UpsertEdge(ctx, UpsertEdgeReq{CompanyID: &compID, SrcID: a, DstID: b, Kind: "not-a-real-edge"}); err == nil {
		t.Fatal("expected error for unknown edge kind")
	}
}

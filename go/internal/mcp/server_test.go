package mcp

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

var v2ToolNames = []string{
	"sc_mechanics",
	"sc_entity_facts",
	"sc_filter_entities",
	"sc_best_prices",
	"sc_query_relations",
	"sc_operator",
}

func connectSession(t *testing.T, server *sdk.Server) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "sc-search-test", Version: "0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func connectDefaultServer(t *testing.T, db *sql.DB) *sdk.ClientSession {
	t.Helper()
	return connectSession(t, NewServer(db))
}

func connectServer(t *testing.T, db *sql.DB, mode ToolMode) *sdk.ClientSession {
	t.Helper()
	return connectSession(t, NewServerWithMode(db, mode))
}

func callTool(t *testing.T, session *sdk.ClientSession, name string, args any) (*sdk.CallToolResult, map[string]any) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: CallTool: %v", name, err)
	}
	env, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("%s: StructuredContent type %T, want map[string]any", name, res.StructuredContent)
	}
	return res, env
}

func listToolNames(t *testing.T, session *sdk.ClientSession) map[string]bool {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	return got
}

func TestV2DefaultSixToolSurfaceAndAnnotations(t *testing.T) {
	t.Setenv("SC_MCP_ENABLE_REMEMBER", "")
	session := connectDefaultServer(t, testfixture.New(t))
	initRes := session.InitializeResult()
	if initRes == nil || !strings.Contains(initRes.Instructions, "sc_mechanics") || !strings.Contains(initRes.Instructions, "Follow-ups") {
		t.Fatalf("expected v2 instructions mentioning sc_mechanics and Follow-ups, got %+v", initRes)
	}
	got := listToolNames(t, session)
	if len(got) != len(v2ToolNames) {
		t.Fatalf("listed %d tools, want %d: %v", len(got), len(v2ToolNames), got)
	}
	for _, name := range v2ToolNames {
		if !got[name] {
			t.Errorf("missing tool %q", name)
		}
	}

	listRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listRes.Tools {
		if tool.Annotations == nil {
			t.Fatalf("tool %q missing Annotations", tool.Name)
		}
		if !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Errorf("tool %q expected ReadOnlyHint+IdempotentHint, got %+v", tool.Name, tool.Annotations)
		}
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Errorf("tool %q expected OpenWorldHint=false, got %v", tool.Name, tool.Annotations.OpenWorldHint)
		}
	}
}

func TestV2MemoryModeIncludesRememberAndSourceHints(t *testing.T) {
	memory.ResetUserSourcesCache()
	srcPath := filepath.Join(t.TempDir(), "SOURCES.md")
	t.Setenv("SC_SEARCH_USER_SOURCES", srcPath)
	t.Setenv("SC_SEARCH_TIPS", filepath.Join(t.TempDir(), "TIPS.md"))

	session := connectServer(t, testfixture.New(t), ToolModeMemory)
	got := listToolNames(t, session)
	if len(got) != len(v2ToolNames)+1 || !got["sc_remember"] {
		t.Fatalf("expected 6 tools + sc_remember, got %v", got)
	}

	res, env := callTool(t, session, "sc_remember", map[string]any{
		"kind":      "source",
		"site_name": "SPViewer",
		"url":       "https://www.spviewer.eu/",
		"domain":    "loadout",
		"note":      "个人常用船参站",
	})
	if res.IsError || env["ok"] != true {
		t.Fatalf("sc_remember source failed: %+v", env)
	}

	// sc_mechanics for ship_loadout should surface the user's private source first.
	_, mechEnv := callTool(t, session, "sc_mechanics", map[string]any{
		"topic": "ship_loadout",
	})
	meta, _ := mechEnv["meta"].(map[string]any)
	if meta["coverage"] != "partial" {
		t.Fatalf("expected coverage=partial for ship_loadout, got %v", meta["coverage"])
	}
	hints, _ := meta["external_hints"].([]any)
	if len(hints) == 0 {
		t.Fatalf("expected external_hints in meta: %+v", meta)
	}
	firstHint, _ := hints[0].(map[string]any)
	if firstHint["site"] != "SPViewer" || firstHint["source_tier"] != "user" {
		t.Fatalf("expected user-private SPViewer hint first, got %+v", firstHint)
	}
}

func TestV2ToolsEndToEndAndCoverageRules(t *testing.T) {
	t.Setenv("SC_SEARCH_USER_SOURCES", filepath.Join(t.TempDir(), "SOURCES.md"))
	t.Setenv("SC_SEARCH_TIPS", filepath.Join(t.TempDir(), "TIPS.md"))
	session := connectDefaultServer(t, testfixture.New(t))

	// 1. Complete coverage on ship facts must omit external_hints & gap_note.
	res, env := callTool(t, session, "sc_entity_facts", map[string]any{
		"name_or_id": "卡拉克",
		"kind":       "ship",
	})
	if res.IsError || env["ok"] != true {
		t.Fatalf("sc_entity_facts failed: %+v", env)
	}
	meta, _ := env["meta"].(map[string]any)
	if meta["coverage"] != "complete" {
		t.Fatalf("expected coverage=complete, got %v", meta["coverage"])
	}
	if _, hasHints := meta["external_hints"]; hasHints {
		t.Fatalf("complete coverage must omit external_hints: %+v", meta)
	}
	data, _ := env["data"].(map[string]any)
	ent, _ := data["entity"].(map[string]any)
	if _, hasID := ent["id"]; hasID {
		t.Fatalf("slimPayload must strip internal id: %+v", ent)
	}

	// 2. Filter items must report partial coverage.
	_, itemEnv := callTool(t, session, "sc_filter_entities", map[string]any{
		"kind": "item",
	})
	itemMeta, _ := itemEnv["meta"].(map[string]any)
	if itemMeta["coverage"] == "complete" {
		t.Fatalf("kind=item must not report complete coverage: %+v", itemMeta)
	}

	// 3. Operator compare & trade_plan & blueprint_chain.
	_, cmpEnv := callTool(t, session, "sc_operator", map[string]any{
		"op":       "compare",
		"entities": []string{"卡拉克", "短剑"},
	})
	if cmpEnv["ok"] != true {
		t.Fatalf("sc_operator compare failed: %+v", cmpEnv)
	}

	_, tradeEnv := callTool(t, session, "sc_operator", map[string]any{
		"op":         "trade_plan",
		"entities":   []string{"卡拉克"},
		"max_budget": 1500000,
		"system":     "Stanton",
	})
	if tradeEnv["ok"] != true {
		t.Fatalf("sc_operator trade_plan failed: %+v", tradeEnv)
	}

	// 4. Best prices & query relations.
	_, priceEnv := callTool(t, session, "sc_best_prices", map[string]any{
		"commodity": "Gold",
	})
	if priceEnv["ok"] != true {
		t.Fatalf("sc_best_prices failed: %+v", priceEnv)
	}
	_, relEnv := callTool(t, session, "sc_query_relations", map[string]any{
		"entity": "Anvil Carrack",
	})
	if relEnv["ok"] != true {
		t.Fatalf("sc_query_relations failed: %+v", relEnv)
	}

	// 5. Missing DB returns IsError=true.
	nilSession := connectDefaultServer(t, nil)
	nilRes, _ := callTool(t, nilSession, "sc_entity_facts", map[string]any{"name_or_id": "Carrack"})
	if !nilRes.IsError {
		t.Fatalf("expected IsError=true when DB is nil")
	}
}

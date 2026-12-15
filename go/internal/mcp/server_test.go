package mcp

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

// orthogonalToolNames is the default 5-tool surface.
var orthogonalToolNames = []string{
	"sc_ask",
	"sc_entity_facts",
	"sc_filter_entities",
	"sc_best_prices",
	"sc_query_relations",
}

// orthogonalDBToolNames are the orthogonal tools that require a database.
var orthogonalDBToolNames = []string{
	"sc_ask",
	"sc_entity_facts",
	"sc_filter_entities",
	"sc_best_prices",
	"sc_query_relations",
}

var allToolNames = []string{
	"sc_resolve_name",
	"sc_entity_facts",
	"sc_search_docs",
	"sc_best_prices",
	"sc_terminal_prices",
	"sc_list_missions",
	"sc_locations",
	"sc_data_freshness",
	"sc_intents",
	"sc_ask",
	"sc_route",
	"sc_worker_run",
	"sc_answer",
	"sc_query_plan",
	"sc_query_relations",
	"sc_filter_entities",
	"sc_blueprint_chain",
	"sc_remember",
}

// dbToolNames are the tools that require a database handle.
var dbToolNames = []string{
	"sc_resolve_name",
	"sc_entity_facts",
	"sc_search_docs",
	"sc_best_prices",
	"sc_terminal_prices",
	"sc_list_missions",
	"sc_locations",
	"sc_data_freshness",
	"sc_ask",
	"sc_worker_run",
	"sc_answer",
	"sc_query_plan",
	"sc_query_relations",
	"sc_filter_entities",
	"sc_blueprint_chain",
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

// connectServer exposes the requested mode explicitly.
func connectServer(t *testing.T, db *sql.DB, mode ToolMode) *sdk.ClientSession {
	t.Helper()
	return connectSession(t, NewServerWithMode(db, mode))
}

// connectDefaultServer exercises the NewServer(db) default path.
func connectDefaultServer(t *testing.T, db *sql.DB) *sdk.ClientSession {
	t.Helper()
	return connectSession(t, NewServer(db))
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

func assertToolNames(t *testing.T, got map[string]bool, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("listed %d tools, want %d: %v", len(got), len(want), got)
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("missing tool %q", name)
		}
	}
}

func assertNoExtraTools(t *testing.T, got map[string]bool, want []string) {
	t.Helper()
	allowed := make(map[string]bool, len(want))
	for _, name := range want {
		allowed[name] = true
	}
	for name := range got {
		if !allowed[name] {
			t.Errorf("unexpected tool %q", name)
		}
	}
}

func toolArgs(t *testing.T, session *sdk.ClientSession, names []string) map[string]any {
	t.Helper()
	args := map[string]any{
		"sc_resolve_name":    map[string]any{"text": "卡拉克"},
		"sc_entity_facts":    map[string]any{"name_or_id": "Anvil Carrack"},
		"sc_search_docs":     map[string]any{"query": "Quantanium"},
		"sc_best_prices":     map[string]any{"commodity": "黄金", "side": "sell"},
		"sc_terminal_prices": map[string]any{"terminal": "Area 18 TDD"},
		"sc_list_missions":   map[string]any{"faction": "Bit Zeros", "limit": 5},
		"sc_locations":       map[string]any{"limit": 5},
		"sc_data_freshness":  map[string]any{},
		"sc_intents":         map[string]any{},
		"sc_ask":             map[string]any{"question": "卡拉克货舱多大", "format": "json"},
		"sc_route":           map[string]any{"question": "卡拉克货舱多大", "primary": "ship_stats"},
		"sc_answer":          map[string]any{"question": "卡拉克货舱多大"},
		"sc_query_plan":      map[string]any{"question": "卡拉克货舱多大"},
		"sc_query_relations": map[string]any{"entity": "Test BP", "rel_type": "blueprint_requires", "direction": "outbound"},
		"sc_filter_entities": map[string]any{"kind": "ship", "min_cargo_scu": 100},
		"sc_blueprint_chain": map[string]any{"blueprint": "Test BP"},
		"sc_remember":        map[string]any{"kind": "tip", "title": "契约测试", "content": "仅写入临时目录"},
	}
	// sc_worker_run is derived from sc_route's plan so the full-mode contract
	// test exercises both tools end to end.
	if containsTool(names, "sc_worker_run") {
		_, routeEnv := callTool(t, session, "sc_route", map[string]any{
			"question": "卡拉克货舱多大",
			"primary":  "ship_stats",
		})
		plan, _ := routeEnv["data"].(map[string]any)
		if plan == nil {
			t.Fatal("sc_route returned no plan data")
		}
		args["sc_worker_run"] = map[string]any{"plan": plan}
	}
	return args
}

func containsTool(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func dataRows(t *testing.T, env map[string]any) []map[string]any {
	t.Helper()
	switch rows := env["data"].(type) {
	case []map[string]any:
		return rows
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			m, ok := row.(map[string]any)
			if !ok {
				t.Fatalf("data row type %T, want map[string]any", row)
			}
			out = append(out, m)
		}
		return out
	default:
		t.Fatalf("data type %T, want array", env["data"])
		return nil
	}
}

func TestServerDefaultOrthogonalTools(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	got := listToolNames(t, session)
	assertToolNames(t, got, orthogonalToolNames)
	assertNoExtraTools(t, got, orthogonalToolNames)
}

func TestServerFullToolsMode(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeFull)
	got := listToolNames(t, session)
	assertToolNames(t, got, allToolNames)
}

func TestServerInvalidModeFallsBack(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolMode("bogus"))
	assertToolNames(t, listToolNames(t, session), orthogonalToolNames)
}

func TestServerToolEnvelope(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	engines := []struct {
		name string
		opts testfixture.Options
	}{
		{name: "fresh", opts: testfixture.Options{UEXGameVersion: testfixture.FreshUEXVersion}},
		{name: "stale", opts: testfixture.Options{UEXGameVersion: testfixture.StaleUEXVersion}},
	}
	modes := []struct {
		name  string
		mode  ToolMode
		tools []string
	}{
		{name: "orthogonal", mode: ToolModeOrthogonal, tools: orthogonalToolNames},
		{name: "full", mode: ToolModeFull, tools: allToolNames},
	}
	for _, mode := range modes {
		mode := mode
		for _, eng := range engines {
			eng := eng
			t.Run(mode.name+"/"+eng.name, func(t *testing.T) {
				t.Setenv("SC_SEARCH_USER_ALIASES", filepath.Join(t.TempDir(), "user_aliases.json"))
				t.Setenv("SC_SEARCH_TIPS", filepath.Join(t.TempDir(), "TIPS.md"))
				session := connectServer(t, testfixture.NewWithOptions(t, eng.opts), mode.mode)
				args := toolArgs(t, session, mode.tools)
				for _, name := range mode.tools {
					name := name
					t.Run(name, func(t *testing.T) {
						res, env := callTool(t, session, name, args[name])
						if res.IsError {
							t.Fatalf("IsError=true env=%v", env)
						}
						assertEnvelope(t, env)
						if env["ok"] != true {
							t.Fatalf("ok=%v env=%v", env["ok"], env)
						}
					})
				}
			})
		}
	}
}

func TestServerPriceStaleMeta(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.NewWithOptions(t, testfixture.Options{
		UEXGameVersion: testfixture.StaleUEXVersion,
	}), ToolModeOrthogonal)
	res, env := callTool(t, session, "sc_best_prices", map[string]any{"commodity": "黄金", "side": "sell"})
	if res.IsError {
		t.Fatalf("IsError=true env=%v", env)
	}
	assertEnvelope(t, env)
	meta, _ := env["meta"].(map[string]any)
	if meta["stale"] != true {
		t.Fatalf("stale meta=%v, want true", meta)
	}
	if meta["source"] != "uex" {
		t.Fatalf("meta.source=%v, want uex", meta["source"])
	}
}

func TestServerBestPricesTradeProfitMeta(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeOrthogonal)
	res, env := callTool(t, session, "sc_best_prices", map[string]any{
		"commodity": "黄金", "side": "sell", "cargo_scu": 10, "max_budget": 35000,
	})
	if res.IsError {
		t.Fatalf("IsError=true env=%v", env)
	}
	assertEnvelope(t, env)
	if rows := dataRows(t, env); len(rows) == 0 {
		t.Fatalf("data must stay a non-empty array: %v", env["data"])
	}
	meta, _ := env["meta"].(map[string]any)
	profit, ok := meta["trade_profit"].(map[string]any)
	if !ok {
		t.Fatalf("meta.trade_profit=%#v", meta["trade_profit"])
	}
	if profit["status"] != "ok" || profit["units_scu"] != 5.0 {
		t.Fatalf("trade_profit=%#v", profit)
	}
}

func TestServerBestPricesTerminalMode(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	t.Run("terminal_only_lists_shelf", func(t *testing.T) {
		session := connectServer(t, testfixture.NewWithOptions(t, testfixture.Options{
			UEXGameVersion: testfixture.StaleUEXVersion,
		}), ToolModeOrthogonal)
		res, env := callTool(t, session, "sc_best_prices", map[string]any{"terminal": "Area 18 TDD"})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		assertEnvelope(t, env)
		rows := dataRows(t, env)
		if len(rows) == 0 {
			t.Fatalf("terminal-only query returned no rows: %v", env)
		}
		sides := map[string]bool{}
		for _, row := range rows {
			if row["terminal"] != "Area 18 TDD" {
				t.Fatalf("row terminal=%v, want Area 18 TDD", row["terminal"])
			}
			if side, _ := row["side"].(string); side != "" {
				sides[side] = true
			}
		}
		if !sides["buy"] || !sides["sell"] {
			t.Fatalf("terminal-only default must list buy+sell, got %v", sides)
		}
		meta, _ := env["meta"].(map[string]any)
		if meta["source"] != "uex" {
			t.Fatalf("meta.source=%v, want uex", meta["source"])
		}
		if meta["stale"] != true {
			t.Fatalf("meta.stale=%v, want true for stale fixture", meta["stale"])
		}
	})
	t.Run("commodity_at_terminal", func(t *testing.T) {
		session := connectServer(t, testfixture.New(t), ToolModeOrthogonal)
		res, env := callTool(t, session, "sc_best_prices", map[string]any{
			"commodity": "黄金", "terminal": "Area 18 TDD", "cargo_scu": 10, "max_budget": 35000,
		})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		assertEnvelope(t, env)
		rows := dataRows(t, env)
		if len(rows) == 0 {
			t.Fatalf("cross query returned no rows: %v", env)
		}
		for _, row := range rows {
			if row["commodity"] != "Gold" {
				t.Fatalf("row commodity=%v, want Gold", row["commodity"])
			}
			if row["terminal"] != "Area 18 TDD" {
				t.Fatalf("row terminal=%v, want Area 18 TDD", row["terminal"])
			}
		}
		meta, _ := env["meta"].(map[string]any)
		if meta["source"] != "uex" {
			t.Fatalf("meta.source=%v, want uex", meta["source"])
		}
		if meta["stale"] != false {
			t.Fatalf("meta.stale=%v, want false for fresh fixture", meta["stale"])
		}
		if _, ok := meta["trade_profit"]; !ok {
			t.Fatalf("cross query with cargo_scu must keep meta.trade_profit: %v", meta)
		}
	})
}

func TestServerBestPricesRequiresCommodityOrTerminal(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeOrthogonal)
	res, env := callTool(t, session, "sc_best_prices", map[string]any{})
	if !res.IsError {
		t.Fatalf("IsError=false env=%v, want true", env)
	}
	assertEnvelope(t, env)
	if env["ok"] != false {
		t.Fatalf("ok=%v, want false", env["ok"])
	}
	msg, _ := env["error"].(string)
	if !strings.Contains(msg, "commodity or terminal is required") {
		t.Fatalf("error=%q, want commodity/terminal requirement", msg)
	}
}

func TestServerFilterEntitiesAbsorbsLocationAndMission(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeOrthogonal)

	t.Run("location_query_and_type", func(t *testing.T) {
		res, env := callTool(t, session, "sc_filter_entities", map[string]any{
			"kind": "location", "query": "Area", "location_type": "terminal", "system": "Stanton", "limit": 10,
		})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		assertEnvelope(t, env)
		rows := dataRows(t, env)
		if len(rows) == 0 {
			t.Fatalf("location filter returned no rows: %v", env)
		}
		for _, row := range rows {
			if row["entity_kind"] != "terminal" {
				t.Fatalf("entity_kind=%v, want terminal", row["entity_kind"])
			}
			if row["system"] != "Stanton" {
				t.Fatalf("system=%v, want Stanton", row["system"])
			}
			name, _ := row["canonical_name"].(string)
			if !strings.Contains(strings.ToLower(name), "area") {
				t.Fatalf("canonical_name=%q, want Area substring", name)
			}
		}
		meta, _ := env["meta"].(map[string]any)
		if _, ok := meta["stale"]; !ok {
			t.Fatalf("location meta must carry freshness: %v", meta)
		}
	})

	t.Run("mission_faction", func(t *testing.T) {
		res, env := callTool(t, session, "sc_filter_entities", map[string]any{
			"kind": "mission", "faction": "Red Wind Linehaul", "limit": 10,
		})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		assertEnvelope(t, env)
		rows := dataRows(t, env)
		if len(rows) != 2 {
			t.Fatalf("mission faction rows=%d, want 2: %v", len(rows), rows)
		}
		for _, row := range rows {
			if row["contractor"] != "Red Wind Linehaul" {
				t.Fatalf("contractor=%v, want Red Wind Linehaul", row["contractor"])
			}
		}
		meta, _ := env["meta"].(map[string]any)
		if _, ok := meta["total"]; !ok {
			t.Fatalf("mission meta missing total: %v", meta)
		}
		if _, ok := meta["truncated"]; !ok {
			t.Fatalf("mission meta missing truncated: %v", meta)
		}
	})

	t.Run("mission_rank_keyword", func(t *testing.T) {
		res, env := callTool(t, session, "sc_filter_entities", map[string]any{
			"kind": "mission", "faction": "Red Wind Linehaul", "rank_keyword": "Senior", "limit": 10,
		})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		rows := dataRows(t, env)
		if len(rows) != 1 {
			t.Fatalf("mission rank rows=%d, want 1: %v", len(rows), rows)
		}
		name, _ := rows[0]["canonical_name"].(string)
		if !strings.Contains(name, "Senior") {
			t.Fatalf("canonical_name=%q, want Senior", name)
		}
	})

	t.Run("mission_query_fallback", func(t *testing.T) {
		res, env := callTool(t, session, "sc_filter_entities", map[string]any{
			"kind": "mission", "query": "Senior", "limit": 10,
		})
		if res.IsError {
			t.Fatalf("IsError=true env=%v", env)
		}
		rows := dataRows(t, env)
		if len(rows) != 1 {
			t.Fatalf("mission query rows=%d, want 1: %v", len(rows), rows)
		}
	})
}

func TestServerNilDB(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	args := map[string]any{
		"sc_resolve_name":    map[string]any{"text": "卡拉克"},
		"sc_entity_facts":    map[string]any{"name_or_id": "Anvil Carrack"},
		"sc_search_docs":     map[string]any{"query": "Quantanium"},
		"sc_best_prices":     map[string]any{"commodity": "黄金"},
		"sc_terminal_prices": map[string]any{"terminal": "Area 18 TDD"},
		"sc_list_missions":   map[string]any{},
		"sc_locations":       map[string]any{},
		"sc_data_freshness":  map[string]any{},
		"sc_ask":             map[string]any{"question": "卡拉克货舱多大", "format": "json"},
		"sc_worker_run":      map[string]any{"plan": map[string]any{"primary": "other", "question": "x", "calls": []any{}}},
		"sc_answer":          map[string]any{"question": "卡拉克货舱多大"},
		"sc_query_plan":      map[string]any{"question": "卡拉克货舱多大"},
		"sc_query_relations": map[string]any{"entity": "Test BP"},
		"sc_filter_entities": map[string]any{"kind": "ship"},
		"sc_blueprint_chain": map[string]any{"blueprint": "Test BP"},
	}
	modes := []struct {
		name  string
		mode  ToolMode
		tools []string
	}{
		{name: "orthogonal", mode: ToolModeOrthogonal, tools: orthogonalDBToolNames},
		{name: "full", mode: ToolModeFull, tools: dbToolNames},
	}
	for _, mode := range modes {
		mode := mode
		t.Run(mode.name, func(t *testing.T) {
			session := connectServer(t, nil, mode.mode)
			for _, name := range mode.tools {
				name := name
				t.Run(name, func(t *testing.T) {
					res, env := callTool(t, session, name, args[name])
					if !res.IsError {
						t.Fatalf("IsError=false env=%v", env)
					}
					assertEnvelope(t, env)
					if env["ok"] != false {
						t.Fatalf("ok=%v env=%v", env["ok"], env)
					}
					if msg, _ := env["error"].(string); msg == "" {
						t.Fatalf("missing error message: %v", env)
					}
				})
			}
		})
	}
}

func TestAskToolReturnsAudit(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	_, env := callTool(t, session, "sc_ask", map[string]any{"question": "卡拉克货舱多大", "format": "json"})
	data, _ := env["data"].(map[string]any)
	audit, ok := data["audit"].(map[string]any)
	if !ok {
		t.Fatalf("sc_ask body missing audit: %v", data)
	}
	if _, ok := audit["verification_ok"]; !ok {
		t.Fatalf("audit missing verification_ok: %v", audit)
	}
	_, env = callTool(t, session, "sc_ask", map[string]any{"question": "你好", "format": "json"})
	data, _ = env["data"].(map[string]any)
	if data["status"] != "not_fact" {
		t.Fatalf("status=%v want not_fact", data["status"])
	}
	if _, ok := data["audit"]; ok {
		t.Fatalf("not_fact must omit audit: %v", data)
	}
}

func TestAskToolBriefSlimsRedundantPayload(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	_, briefEnv := callTool(t, session, "sc_ask", map[string]any{
		"question": "货舱 100 SCU 以上且游戏内能买到的运输船", "format": "json",
	})
	briefData, _ := briefEnv["data"].(map[string]any)
	if _, hasTrace := briefData["trace"]; hasTrace {
		t.Fatalf("default brief sc_ask must omit trace: %v", briefData)
	}
	if _, hasBrowser := briefData["browser"]; hasBrowser {
		t.Fatalf("mcp_only brief sc_ask must omit browser: %v", briefData)
	}
	_, fullEnv := callTool(t, session, "sc_ask", map[string]any{
		"question":     "货舱 100 SCU 以上且游戏内能买到的运输船",
		"format":       "json",
		"detail_level": "full",
		"trace_level":  "compact",
	})
	fullData, _ := fullEnv["data"].(map[string]any)
	if _, hasTrace := fullData["trace"]; !hasTrace {
		t.Fatalf("full sc_ask with trace_level=compact must keep trace: %v", fullData)
	}
}

func assertEnvelope(t *testing.T, env map[string]any) {
	t.Helper()
	if _, ok := env["ok"]; !ok {
		t.Fatalf("envelope missing ok: %v", env)
	}
	if _, ok := env["data"]; !ok {
		t.Fatalf("envelope missing data: %v", env)
	}
	if _, ok := env["meta"].(map[string]any); !ok {
		t.Fatalf("envelope missing meta object: %v", env)
	}
}

func TestServerToolAnnotationsAndInstructions(t *testing.T) {
	session := connectServer(t, testfixture.New(t), ToolModeMemory)
	initRes := session.InitializeResult()
	if initRes == nil || strings.TrimSpace(initRes.Instructions) == "" {
		t.Fatalf("server initialize result missing Instructions: %+v", initRes)
	}
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range res.Tools {
		if tool.Annotations == nil {
			t.Fatalf("tool %q missing Annotations", tool.Name)
		}
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Errorf("tool %q OpenWorldHint=%v want false", tool.Name, tool.Annotations.OpenWorldHint)
		}
		if tool.Name == "sc_remember" {
			if tool.Annotations.ReadOnlyHint {
				t.Errorf("sc_remember must not set ReadOnlyHint=true")
			}
			continue
		}
		if !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Errorf("tool %q expected ReadOnlyHint+IdempotentHint, got %+v", tool.Name, tool.Annotations)
		}
	}
}

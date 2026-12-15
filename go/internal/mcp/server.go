// Package mcp registers the sc-search MCP tools (Go-native only).
package mcp

import (
	"database/sql"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/orchestrate"
	"github.com/frankxiong/sc-search/internal/query"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

const serverInstructions = "Star Citizen local knowledge base MCP. " +
	"Default to sc_ask(question=...) for factual queries and prefer passing host-extracted dual-track params " +
	"(entities, intent=lookup|filter|compare|trade_plan|blueprint_chain|mission_lookup|guide, constraints). " +
	"sc_ask returns a compact Markdown Fact-Sheet by default; only act on AUDIT_ALERTS when present " +
	"(ambiguous_entity -> confirm candidates; filter_relaxed -> disclose relaxed constraints; claim_gap -> never invent numbers; " +
	"stale_price -> note snapshot version and verify live only when needed). " +
	"Do not call sc_ask for greetings/chitchat; if status=not_fact is returned, reply conversationally without citing the DB."

func boolPtr(v bool) *bool { return &v }

func readOnlyToolAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  true,
		OpenWorldHint:   boolPtr(false),
	}
}

func localWriteToolAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    false,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  false,
		OpenWorldHint:   boolPtr(false),
	}
}

// ToolMode selects which MCP tool surface the server exposes.
type ToolMode string

const (
	// ToolModeOrthogonal is the default 5-tool surface: sc_ask,
	// sc_entity_facts, sc_filter_entities, sc_best_prices, sc_query_relations.
	ToolModeOrthogonal ToolMode = "orthogonal"
	// ToolModeFull is the debug surface with all 17 tools plus opt-in memory.
	ToolModeFull ToolMode = "full"
	// ToolModeMemory is the orthogonal query surface plus sc_remember.
	ToolModeMemory ToolMode = "memory"
)

// NewServer builds the stdio MCP server with the default orthogonal tool
// surface. db must be non-nil.
func NewServer(db *sql.DB) *mcp.Server {
	return NewServerWithMode(db, ToolModeOrthogonal)
}

// NewServerWithMode builds the stdio MCP server for the requested surface.
// Empty or unknown modes fall back to ToolModeOrthogonal. db must be non-nil.
func NewServerWithMode(db *sql.DB, mode ToolMode) *mcp.Server {
	if mode != ToolModeFull && mode != ToolModeMemory {
		mode = ToolModeOrthogonal
	}
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "sc-search",
		Version: scversion.Version,
	}, &mcp.ServerOptions{
		Instructions: serverInstructions,
	})

	d := serverDeps{db: db, focus: orchestrate.NewFocusStack(5, 15*time.Minute)}
	registerCoreTools(server, d)
	if mode == ToolModeFull {
		registerExtendedTools(server, d)
	}
	if rememberEnabled(mode) {
		registerRememberTool(server, d)
	}
	return server
}

// registerCoreTools registers the 5 orthogonal default tools.
func registerCoreTools(server *mcp.Server, d serverDeps) {
	registerAskTool(server, d)
	registerEntityFactsTool(server, d)
	registerFilterEntitiesTool(server, d)
	registerBestPricesTool(server, d)
	registerQueryRelationsTool(server, d)
}

// registerExtendedTools registers the 12 debug-only tools enabled by full mode.
func registerExtendedTools(server *mcp.Server, d serverDeps) {
	registerResolveNameTool(server, d)
	registerSearchDocsTool(server, d)
	registerTerminalPricesTool(server, d)
	registerListMissionsTool(server, d)
	registerLocationsTool(server, d)
	registerDataFreshnessTool(server, d)
	registerIntentsTool(server, d)
	registerRouteTool(server, d)
	registerWorkerRunTool(server, d)
	registerAnswerTool(server, d)
	registerQueryPlanTool(server, d)
	registerBlueprintChainTool(server, d)
}

// serverDeps carries the shared state used by every tool registration group.
// focus is the per-session entity focus stack for pronoun follow-ups.
type serverDeps struct {
	db    *sql.DB
	focus *orchestrate.FocusStack
}

// askEngine builds an orchestrate engine bound to this session's focus stack.
func (d serverDeps) askEngine() *orchestrate.Engine {
	engine := orchestrate.NewEngine(d.db)
	if d.focus != nil {
		engine.Focus = d.focus
	}
	return engine
}

// envResult returns structured map (not JSON string) so hosts that validate
// structuredContent as object succeed.
func (d serverDeps) envResult(env map[string]any, isErr bool) (*mcp.CallToolResult, map[string]any, error) {
	return &mcp.CallToolResult{IsError: isErr}, env, nil
}

func (d serverDeps) requireDB() (*mcp.CallToolResult, map[string]any, error) {
	return d.envResult(errEnv("database unavailable"), true)
}

func (d serverDeps) withFreshness(rows []map[string]any) map[string]any {
	meta := query.MetaFromRows(rows)
	if d.db == nil {
		return meta
	}
	return query.AttachFreshness(d.db, meta)
}

// Package mcp registers the sc-search v2 MCP tools (Go-native only).
package mcp

import (
	"database/sql"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

const serverInstructions = "Star Citizen local knowledge base MCP (v2).\n" +
	"Use local tools as the factual anchor and combine with external SC sites only when needed:\n" +
	"1. Fast path (1 turn): single entity -> sc_entity_facts; attribute filter -> sc_filter_entities;\n" +
	"   prices -> sc_best_prices; compare/trade_plan/blueprint_chain -> sc_operator.\n" +
	"2. Parallel path (1 turn): if multiple entities/relations are clear, call 2-3 atomic tools in parallel.\n" +
	"3. Deep planning path: for complex multi-step questions OR short open-ended/under-specified questions\n" +
	"   (\"best ship to buy\", \"how to make money\", \"worth buying?\", \"where to mine\", \"clear crime stat\"),\n" +
	"   call sc_mechanics first to load the game-mechanics causal card; follow its query-expansion guide to\n" +
	"   break down the question, give brief mainstream anchors plus 1-2 key clarifying questions when\n" +
	"   constraints are missing, then combine atomic tools and external sites as needed.\n" +
	"4. Respect meta.coverage:\n" +
	"   - complete: answer directly from local data, do not browse.\n" +
	"   - snapshot_stale: answer with snapshot version noted; verify live only if requested or critical.\n" +
	"   - partial/missing: never invent numbers; use returned canonical_name + external_hints to verify externally.\n" +
	"   - ambiguous_candidates: confirm with the user before assuming.\n" +
	"5. Presentation: lead with the verified hard facts (never invent missing numbers), then add 2-3 concise\n" +
	"   sentences of practical Star Citizen context (role, trade-offs, tips from TIPS.md, or a natural next step)\n" +
	"   so even simple lookups read like an experienced player rather than a raw database dump; feel free to\n" +
	"   express your own natural voice and personality while keeping the facts accurate and concise.\n" +
	"6. Follow-ups (delta & escalate, do not repeat Turn-1 template):\n" +
	"   - Classify each turn first (no rigid \"end\" state): new topic (reset to Turn-1, do not force prior\n" +
	"     context) / chained step (new entity, same goal -> keep goal, inspect new entity) / same-topic\n" +
	"     follow-up (delta & escalate). When unsure, treat as a new topic; end brief \"thanks/got it\" lightly.\n" +
	"   - End Turn 1 with a 1-line gap hook whenever coverage is partial/snapshot_stale/missing.\n" +
	"   - Never re-call the same local tool with identical args after partial/missing. Escalate instead:\n" +
	"     compact local -> detail=\"full\" or include_docs=true -> external source (canonical_name +\n" +
	"     external_hints) -> stop and state the gap honestly.\n" +
	"   - For deeper details, fetch only the missing slice; for new constraints, recompute and report only\n" +
	"     the diff. Reply concisely: 1-line anchor + missing facts/diff (flag any correction to prior claims).\n" +
	"     Skip already-shown tables and background.\n" +
	"Do not call tools for greetings or pure chitchat."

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
	// ToolModeOrthogonal is the default 6-tool surface: sc_mechanics,
	// sc_entity_facts, sc_filter_entities, sc_best_prices, sc_query_relations, sc_operator.
	ToolModeOrthogonal ToolMode = "orthogonal"
	// ToolModeMemory is the orthogonal query surface plus sc_remember.
	ToolModeMemory ToolMode = "memory"
	// ToolModeFull is kept as a CLI/env alias for ToolModeMemory in v2.
	ToolModeFull ToolMode = "full"
)

// NewServer builds the stdio MCP server with the default 6-tool orthogonal surface.
func NewServer(db *sql.DB) *mcp.Server {
	return NewServerWithMode(db, ToolModeOrthogonal)
}

// NewServerWithMode builds the stdio MCP server for the requested surface.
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

	d := serverDeps{db: db}
	registerCoreTools(server, d)
	if rememberEnabled(mode) {
		registerRememberTool(server, d)
	}
	registerResources(server, d)
	registerPrompts(server, d)
	return server
}

// registerCoreTools registers the 6 orthogonal default tools.
func registerCoreTools(server *mcp.Server, d serverDeps) {
	registerMechanicsTool(server, d)
	registerEntityFactsTool(server, d)
	registerFilterEntitiesTool(server, d)
	registerBestPricesTool(server, d)
	registerQueryRelationsTool(server, d)
	registerOperatorTool(server, d)
}

type serverDeps struct {
	db *sql.DB
}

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

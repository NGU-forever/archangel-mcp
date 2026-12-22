package mcp

import (
	"context"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/search"
)

// RememberIn is the optional private-memory write tool input. It never accepts
// a file path: targets are locked to the user config directory.
type RememberIn struct {
	Kind       string `json:"kind" jsonschema:"alias, tip, or source"`
	Alias      string `json:"alias,omitempty" jsonschema:"private alias text (alias mode, <=32 chars)"`
	Target     string `json:"target,omitempty" jsonschema:"existing canonical name or alias (alias mode)"`
	TargetKind string `json:"target_kind,omitempty" jsonschema:"ship|commodity|location|... (alias mode, default ship)"`
	Lang       string `json:"lang,omitempty" jsonschema:"alias language tag, default zh"`
	Title      string `json:"title,omitempty" jsonschema:"tip title (tip mode, <=80 chars)"`
	Content    string `json:"content,omitempty" jsonschema:"tip body (tip mode, <=500 chars)"`
	SiteName   string `json:"site_name,omitempty" jsonschema:"trusted site display name (source mode)"`
	URL        string `json:"url,omitempty" jsonschema:"trusted site http/https URL (source mode)"`
	Domain     string `json:"domain,omitempty" jsonschema:"domain: mining|trade|loadout|blueprint|mission|ship|wiki|general (source mode)"`
	Note       string `json:"note,omitempty" jsonschema:"optional usage note (source mode)"`
}

// registerRememberTool exposes the opt-in sc_remember tool. It is only called
// from NewServerWithMode when memory/full mode or SC_MCP_ENABLE_REMEMBER=1 is set.
func registerRememberTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "sc_remember",
		Description: "Opt-in private memory write: remember alias (private ship/commodity slang), tip (append to local TIPS.md), or source (add a trusted Star Citizen website to private SOURCES.md). " +
			"Writes only to the user config dir; target aliases are validated against the local DB first. " +
			"Enable with SC_MCP_TOOLS=memory/full or SC_MCP_ENABLE_REMEMBER=1.",
		InputSchema: inputSchemaWithEnums[RememberIn](map[string][]string{
			"kind":        enumRememberKinds,
			"target_kind": enumEntityKinds,
			"domain":      enumRememberDomains,
		}),
		Annotations: localWriteToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input RememberIn) (*mcp.CallToolResult, map[string]any, error) {
		return d.remember(input)
	})
}

func (d serverDeps) remember(in RememberIn) (*mcp.CallToolResult, map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(in.Kind)) {
	case "alias":
		sqlDB, release := d.acquireDB()
		defer release()
		entry, err := memory.RememberAlias(memory.DBValidator(sqlDB), in.Alias, in.Target, in.TargetKind, in.Lang)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		search.Invalidate(sqlDB)
		return d.envResult(okEnv(map[string]any{
			"mode": "alias", "alias": entry.Alias, "target": entry.Target,
			"kind": entry.Kind, "lang": entry.Lang, "path": memory.ResolveUserAliasesPath(),
		}, map[string]any{}), false)
	case "tip":
		path, err := memory.AppendTip(in.Title, in.Content)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		return d.envResult(okEnv(map[string]any{
			"mode": "tip", "title": in.Title, "path": path,
		}, map[string]any{}), false)
	case "source":
		entry, err := memory.AppendSource(in.SiteName, in.URL, in.Domain, in.Note)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		return d.envResult(okEnv(map[string]any{
			"mode": "source", "site_name": entry.SiteName, "url": entry.URL,
			"domain": entry.Domain, "path": memory.ResolveUserSourcesPath(),
		}, map[string]any{}), false)
	default:
		return d.envResult(errEnv("kind must be 'alias', 'tip', or 'source'"), true)
	}
}

// rememberEnabled decides the opt-in surface without changing the default 5
// orthogonal query tools.
func rememberEnabled(mode ToolMode) bool {
	if mode == ToolModeMemory || mode == ToolModeFull {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SC_MCP_ENABLE_REMEMBER"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

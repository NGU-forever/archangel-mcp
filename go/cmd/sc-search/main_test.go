package main

import (
	"testing"

	scmcp "github.com/frankxiong/sc-search/internal/mcp"
)

func TestMCPToolModeResolution(t *testing.T) {
	cases := []struct {
		name string
		env  string
		args []string
		want scmcp.ToolMode
	}{
		{name: "default_orthogonal", env: "", want: scmcp.ToolModeOrthogonal},
		{name: "env_full", env: "full", want: scmcp.ToolModeFull},
		{name: "env_memory", env: "memory", want: scmcp.ToolModeMemory},
		{name: "flag_full", env: "", args: []string{"--tools=full"}, want: scmcp.ToolModeFull},
		{name: "flag_overrides_env", env: "full", args: []string{"--tools=orthogonal"}, want: scmcp.ToolModeOrthogonal},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SC_MCP_TOOLS", tc.env)
			if got := mcpToolMode(tc.args); got != tc.want {
				t.Fatalf("mcpToolMode(%v) env=%q = %q, want %q", tc.args, tc.env, got, tc.want)
			}
		})
	}
}

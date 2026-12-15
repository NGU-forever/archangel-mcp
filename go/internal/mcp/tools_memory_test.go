package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func memoryToolNames() []string {
	return append(append([]string{}, v2ToolNames...), "sc_remember")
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

func TestServerMemoryModeAddsRemember(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeMemory)
	assertToolNames(t, listToolNames(t, session), memoryToolNames())
}

func TestServerEnableRememberEnvKeepsOrthogonalQueryTools(t *testing.T) {
	t.Setenv("SC_MCP_ENABLE_REMEMBER", "1")
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	assertToolNames(t, listToolNames(t, session), memoryToolNames())
}

func TestRememberTipWritesOnlyToPrivatePath(t *testing.T) {
	tips := filepath.Join(t.TempDir(), "TIPS.md")
	t.Setenv("SC_SEARCH_TIPS", tips)
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectServer(t, testfixture.New(t), ToolModeMemory)
	res, env := callTool(t, session, "sc_remember", map[string]any{
		"kind": "tip", "title": "测试标题", "content": "测试内容",
	})
	if res.IsError {
		t.Fatalf("IsError=true env=%v", env)
	}
	raw, err := os.ReadFile(tips)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("tip was not written")
	}
}

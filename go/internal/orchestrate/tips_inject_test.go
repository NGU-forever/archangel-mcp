package orchestrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
)

func TestInjectUserTipsAddsWarning(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	dir := t.TempDir()
	path := filepath.Join(dir, "TIPS.md")
	body := "## Carrack 改装\n优先升级护盾与量子引擎，别先改导弹槽。\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_TIPS", path)
	t.Setenv("SC_SEARCH_DB", "")

	st := &State{Question: "Carrack 怎么改装", Status: StatusCompleted}
	blocks := AnswerBlocks{}
	injectUserTips(st, &blocks)
	if len(blocks.Warnings) != 1 {
		t.Fatalf("warnings=%v want 1 tip", blocks.Warnings)
	}
	if !strings.Contains(blocks.Warnings[0], "本机 TIPS") || !strings.Contains(blocks.Warnings[0], "Carrack 改装") {
		t.Fatalf("unexpected warning=%q", blocks.Warnings[0])
	}
}

func TestInjectUserTipsSkipsNotFact(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	dir := t.TempDir()
	path := filepath.Join(dir, "TIPS.md")
	if err := os.WriteFile(path, []byte("## Carrack 改装\n优先护盾。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_TIPS", path)

	st := &State{Question: "Carrack 改装", Status: StatusNotFact}
	blocks := AnswerBlocks{}
	injectUserTips(st, &blocks)
	if len(blocks.Warnings) != 0 {
		t.Fatalf("not_fact must not inject tips: %v", blocks.Warnings)
	}
}

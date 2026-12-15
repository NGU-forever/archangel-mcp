package mechanics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedCardsLoadAndSearch(t *testing.T) {
	store := NewStore(t.TempDir())
	cards := store.Search("", "挖矿 信号值 品质", 2)
	if len(cards) == 0 {
		t.Fatal("expected mining card match")
	}
	if cards[0].Topic != "mining_and_crafting" {
		t.Fatalf("top topic=%q want mining_and_crafting", cards[0].Topic)
	}
	if len(cards[0].ExternalDomains) == 0 {
		t.Fatalf("expected external_domains on mining card")
	}

	exact := store.Search("ship_loadout", "", 2)
	if len(exact) != 1 || exact[0].Topic != "ship_loadout" {
		t.Fatalf("exact topic lookup failed: %+v", exact)
	}

	partial := store.Search("trading", "", 2)
	if len(partial) != 1 || partial[0].Topic != "trading_and_hauling" {
		t.Fatalf("partial topic lookup failed: %+v", partial)
	}
}

func TestHotReloadDirectoryOverride(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if got := store.Search("mining_and_crafting", "", 1); len(got) != 1 || got[0].Source != "embedded" {
		t.Fatalf("expected embedded fallback, got %+v", got)
	}

	override := `---
topic: mining_and_crafting
title: 自定义挖矿卡片
version: 4.11
keywords: 挖矿, custom
local_coverage: complete
external_domains: mining
---

## 自定义规则
测试热加载。
`
	if err := os.WriteFile(filepath.Join(dir, "mining_and_crafting.md"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	got := store.Search("mining_and_crafting", "", 1)
	if len(got) != 1 || got[0].Title != "自定义挖矿卡片" || got[0].Version != "4.11" {
		t.Fatalf("override not loaded: %+v", got)
	}
}

func TestEmbeddedCardsMatchRepoDataMechanics(t *testing.T) {
	repoDir := filepath.Join("..", "..", "..", "data", "mechanics")
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		t.Skip("data/mechanics not present in cwd")
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		diskRaw, err := os.ReadFile(filepath.Join(repoDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		embRaw, err := embeddedFS.ReadFile("cards/" + e.Name())
		if err != nil {
			t.Fatalf("embedded cards missing %s: %v", e.Name(), err)
		}
		if string(diskRaw) != string(embRaw) {
			t.Fatalf("embedded card %s out of sync with data/mechanics/%s", e.Name(), e.Name())
		}
	}
}

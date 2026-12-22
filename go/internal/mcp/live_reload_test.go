package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/search"
)

func seedMinimalKnowledgeDB(t *testing.T, path, gameVersion, shipName string) {
	t.Helper()
	conn, err := ingest.Open(path)
	if err != nil {
		t.Fatalf("ingest.Open(%s): %v", path, err)
	}
	defer conn.Close()
	if err := ingest.InitDB(conn); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	if _, err := conn.Exec(`INSERT OR REPLACE INTO db_meta (key, value) VALUES ('active_game_version', ?)`, gameVersion); err != nil {
		t.Fatalf("db_meta: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO entities (kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES ('ship', ?, ?, ?, ?, 'scw_api', '2026-12-20T00:00:00Z')`,
		shipName, search.NormalizeName(shipName), "测试舰船", gameVersion); err != nil {
		t.Fatalf("insert ship: %v", err)
	}
}

func TestMCPSeamlessDBHotSwap(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sc_knowledge.sqlite")
	seedMinimalKnowledgeDB(t, dbPath, "4.10.3", "Anvil Carrack")

	live, err := db.OpenLiveReadOnly(dbPath)
	if err != nil {
		t.Fatalf("OpenLiveReadOnly: %v", err)
	}
	defer live.Close()
	live.SetCheckInterval(0)
	live.SetOnRetire(func(old *sql.DB) {
		search.Invalidate(old)
	})

	session := connectSession(t, NewServerWithLiveDB(live, ToolModeOrthogonal))

	readStatusVersion := func() string {
		t.Helper()
		res, err := session.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: uriMetaStatus})
		if err != nil || len(res.Contents) == 0 {
			t.Fatalf("ReadResource status: err=%v res=%+v", err, res)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(res.Contents[0].Text), &payload); err != nil {
			t.Fatalf("decode status json: %v", err)
		}
		ver, _ := payload["live_game_version"].(string)
		return ver
	}

	if got := readStatusVersion(); got != "4.10.3" {
		t.Fatalf("initial status live_game_version = %q, want 4.10.3", got)
	}

	// Atomically swap in a 5.0.0 DB with a new ship entity.
	tmpPath := filepath.Join(dir, "sc_knowledge.sqlite.tmp")
	seedMinimalKnowledgeDB(t, tmpPath, "5.0.0", "RSI Polaris")
	if err := os.Rename(tmpPath, dbPath); err != nil {
		t.Fatalf("atomic rename: %v", err)
	}

	// Same MCP session immediately sees 5.0.0 and the newly added ship without restart.
	if got := readStatusVersion(); got != "5.0.0" {
		t.Fatalf("post-swap status live_game_version = %q, want 5.0.0", got)
	}
	res, env := callTool(t, session, "sc_entity_facts", map[string]any{
		"name_or_id": "RSI Polaris",
		"kind":       "ship",
	})
	if res.IsError || env["ok"] != true {
		t.Fatalf("expected RSI Polaris after hot-swap, got isErr=%v env=%+v", res.IsError, env)
	}
}

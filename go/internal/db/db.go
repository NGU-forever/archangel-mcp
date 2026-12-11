package db

import (
	"database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/repo"
)

// Open opens the knowledge SQLite DB using contract D priority:
// SC_SEARCH_DB -> <repo>/data/sc_knowledge.sqlite -> ~/.config/sc-search/config.json.
func Open(repoRoot string) (*sql.DB, error) {
	path := repo.ResolveDBPath(repoRoot)
	if path == "" {
		return nil, fmt.Errorf("db: no database path; set SC_SEARCH_DB or run: sc-search install")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("database missing: %s; run sc-search install or the Python ingest first", path)
	}
	// modernc driver name is "sqlite"
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	// MCP/CLI opens must be self-healing: migrate legacy layouts and create the
	// canonical/staging/serving tables before any query touches them.
	if err := ingest.InitDB(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return conn, nil
}

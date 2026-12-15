package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	_ "modernc.org/sqlite"

	"github.com/frankxiong/sc-search/internal/repo"
)

// OpenReadOnly opens an existing knowledge DB without migrating or writing.
// It is used by `sc-search serve`, `doctor`, MCP and ask so query paths never
// execute ingest.InitDB DDL writes. The returned pool allows concurrent reads.
func OpenReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("db: empty read-only path")
	}
	if st, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("database missing: %s", path)
	} else if st.IsDir() {
		return nil, fmt.Errorf("database path is a directory: %s", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	conn, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	n := readPoolSize()
	conn.SetMaxOpenConns(n)
	conn.SetMaxIdleConns(n)
	conn.SetConnMaxIdleTime(5 * time.Minute)
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// OpenForRead resolves the DB path (contract D: SC_SEARCH_DB, repo data dir,
// then user config) and opens it read-only.
func OpenForRead(repoRoot string) (*sql.DB, error) {
	path := repo.ResolveDBPath(repoRoot)
	if path == "" {
		return nil, fmt.Errorf("db: no database path; set SC_SEARCH_DB or run: sc-search install")
	}
	return OpenReadOnly(path)
}

// readPoolSize clamps GOMAXPROCS into [2, 4] concurrent read connections.
func readPoolSize() int {
	return min(max(runtime.GOMAXPROCS(0), 2), 4)
}

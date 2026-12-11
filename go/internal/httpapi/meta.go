package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	payload, err := s.metaPayload(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) metaPayload(ctx context.Context) (map[string]any, error) {
	version, _ := query.LiveGameVersion(s.db)
	payload := map[string]any{
		"ok":           true,
		"version":      s.cfg.Version,
		"game_version": version,
		"db_path":      s.cfg.DBPath,
	}
	if st, err := os.Stat(s.cfg.DBPath); err == nil {
		payload["db_size_bytes"] = st.Size()
	}
	counts, total, err := tableCounts(ctx, s.db)
	if err != nil {
		return nil, err
	}
	payload["entities"] = total
	payload["entities_by_kind"] = counts
	rows, err := query.DataFreshness(s.db, "")
	if err != nil {
		return nil, err
	}
	annotated, meta := query.AnnotateFreshnessRows(s.db, rows)
	payload["sources"] = annotated
	payload["stale"] = meta["stale_any"]
	payload["overlay"] = readOverlayInfo(filepath.Dir(s.cfg.DBPath))
	return payload, nil
}

func tableCounts(ctx context.Context, conn *sql.DB) (map[string]int, int, error) {
	rows, err := conn.QueryContext(ctx, `SELECT kind, COUNT(*) FROM entities GROUP BY kind ORDER BY kind`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := map[string]int{}
	total := 0
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, 0, err
		}
		out[kind] = n
		total += n
	}
	return out, total, rows.Err()
}

func readOverlayInfo(dir string) map[string]any {
	out := map[string]any{"present": false}
	for _, name := range []string{"market_overlay.json.gz", "market_overlay.json"} {
		path := filepath.Join(dir, name)
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			continue
		}
		out["present"] = true
		out["path"] = path
		out["size_bytes"] = st.Size()
		if raw, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil && len(raw) <= 1<<20 {
			var manifest map[string]any
			if json.Unmarshal(raw, &manifest) == nil {
				out["game_version"] = manifest["game_version"]
				out["generated_at"] = manifest["generated_at"]
				out["row_count"] = manifest["row_count"]
			}
		}
		return out
	}
	return out
}

func queryLiveVersion(ctx context.Context, conn *sql.DB) (string, error) {
	_ = ctx
	version, err := query.LiveGameVersion(conn)
	return strings.TrimSpace(version), err
}

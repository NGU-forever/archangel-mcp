package query

import (
	"database/sql"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

func SearchDocs(db *sql.DB, queryText string, limit int) ([]map[string]any, error) {
	q := strings.TrimSpace(queryText)
	if q == "" {
		return []map[string]any{}, nil
	}
	if limit <= 0 {
		limit = 5
	}
	fetchLimit := limit * 3
	if fetchLimit < 10 {
		fetchLimit = 10
	}
	ftsQuery := strings.Join(strings.Fields(q), " ")
	rows, err := db.Query(`
		SELECT d.id, d.title, d.url, d.body, d.source, d.game_version, d.entity_id,
		       snippet(documents_fts, 1, '[', ']', '…', 24) AS snippet
		FROM documents_fts
		JOIN documents d ON d.id = documents_fts.rowid
		WHERE documents_fts MATCH ?
		ORDER BY rank
		LIMIT ?
	`, ftsQuery, fetchLimit)
	if err != nil {
		like := "%" + q + "%"
		rows2, err2 := db.Query(`
			SELECT id, title, url, body, source, game_version, entity_id,
			       substr(body, 1, 160) AS snippet
			FROM documents
			WHERE title LIKE ? OR body LIKE ?
			LIMIT ?
		`, like, like, fetchLimit)
		if err2 != nil {
			return nil, err2
		}
		defer rows2.Close()
		items, scanErr := scanMaps(rows2)
		if scanErr != nil {
			return nil, scanErr
		}
		return rankDocsByFreshness(db, items, limit), nil
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return nil, err
	}
	return rankDocsByFreshness(db, items, limit), nil
}

// rankDocsByFreshness keeps FTS relevance order within the current major
// version while pushing prior-major documents (e.g. 4.x patch notes under 5.0)
// behind current ones and ordering patch notes newest-first on ties.
func rankDocsByFreshness(db *sql.DB, items []map[string]any, limit int) []map[string]any {
	if len(items) <= 1 {
		return items
	}
	live, _ := LiveGameVersion(db)
	liveMaj, hasLive := MajorVersion(live)
	sort.SliceStable(items, func(i, j int) bool {
		gi := anyx.String(items[i]["game_version"])
		gj := anyx.String(items[j]["game_version"])
		if hasLive {
			mi, oki := MajorVersion(gi)
			mj, okj := MajorVersion(gj)
			staleI := oki && mi < liveMaj
			staleJ := okj && mj < liveMaj
			if staleI != staleJ {
				return !staleI
			}
		}
		if anyx.String(items[i]["source"]) == "patch_notes" && anyx.String(items[j]["source"]) == "patch_notes" {
			ni, oki := VersionNum(gi)
			nj, okj := VersionNum(gj)
			if oki && okj && ni != nj {
				return ni > nj
			}
		}
		return false
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

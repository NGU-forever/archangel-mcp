package search

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/frankxiong/sc-search/internal/memory"
)

// reloadCheckInterval throttles the mtime check on file-backed DBs. Tests may
// set it to 0 to observe reloads immediately without sleeping.
var reloadCheckInterval = time.Second

// indexSnapshot is an immutable snapshot published atomically for lock-free
// hot-path reads.
type indexSnapshot struct {
	idx       *Index
	checkedAt time.Time
	isMemory  bool
}

// cacheEntry is the per-*sql.DB cache slot. Hot-path reads load snap
// lock-free via atomic.Pointer; entry.mu only serializes freshness checks and
// reloads.
type cacheEntry struct {
	snap   atomic.Pointer[indexSnapshot]
	mu     sync.Mutex
	stamp  string
	dbPath string
}

var cache sync.Map // map[*sql.DB]*cacheEntry

func cacheEntryFor(db *sql.DB) *cacheEntry {
	if existing, ok := cache.Load(db); ok {
		return existing.(*cacheEntry)
	}
	entry := &cacheEntry{}
	actual, _ := cache.LoadOrStore(db, entry)
	return actual.(*cacheEntry)
}

// ForDB returns the cached index for db, hot-reloading file-backed DBs when the
// DB file, its WAL sidecar or the private alias file changes on disk. A nil db
// or a load failure yields an empty index so callers can always degrade safely.
func ForDB(db *sql.DB) *Index {
	if db == nil {
		return newIndex()
	}
	entry := cacheEntryFor(db)
	if snap := entry.snap.Load(); snap != nil {
		if snap.isMemory {
			return snap.idx
		}
		if interval := reloadCheckInterval; interval > 0 && time.Since(snap.checkedAt) < interval {
			return snap.idx
		}
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	snap := entry.snap.Load()
	if snap == nil {
		entry.dbPath = mainDBPath(db)
		isMemory := entry.dbPath == ""
		stamp := ""
		if !isMemory {
			stamp = combinedStamp(entry.dbPath)
		}
		idx := Load(db)
		entry.stamp = stamp
		entry.snap.Store(&indexSnapshot{idx: idx, checkedAt: time.Now(), isMemory: isMemory})
		return idx
	}
	if snap.isMemory {
		return snap.idx
	}
	if interval := reloadCheckInterval; interval > 0 && time.Since(snap.checkedAt) < interval {
		return snap.idx
	}
	stamp := combinedStamp(entry.dbPath)
	if stamp == entry.stamp {
		entry.snap.Store(&indexSnapshot{idx: snap.idx, checkedAt: time.Now(), isMemory: false})
		return snap.idx
	}
	return entry.reloadLocked(db, snap.idx, stamp)
}

// reloadLocked rebuilds the index under entry.mu, keeping the previous snapshot
// when the DB looks transiently empty (e.g. mid atomic swap).
func (entry *cacheEntry) reloadLocked(db *sql.DB, prev *Index, stamp string) *Index {
	newIdx := Load(db)
	if len(newIdx.entities) == 0 && prev != nil && len(prev.entities) > 0 {
		entry.snap.Store(&indexSnapshot{idx: prev, checkedAt: time.Now(), isMemory: false})
		return prev
	}
	entry.stamp = stamp
	entry.snap.Store(&indexSnapshot{idx: newIdx, checkedAt: time.Now(), isMemory: false})
	return newIdx
}

// Invalidate drops the cached index for db (used by tests and after ingest).
func Invalidate(db *sql.DB) {
	if db != nil {
		cache.Delete(db)
	}
}

// mainDBPath reads the main SQLite file path from PRAGMA database_list. An empty
// result marks an in-memory (or otherwise pathless) DB.
func mainDBPath(db *sql.DB) string {
	rows, err := db.Query("PRAGMA database_list")
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if err := rows.Scan(&seq, &name, &file); err != nil {
			continue
		}
		if name == "main" {
			return strings.TrimSpace(file)
		}
	}
	return ""
}

// combinedStamp fingerprints the DB file, its -wal sidecar and the private alias
// file so any external mutation triggers a rebuild.
func combinedStamp(dbPath string) string {
	return strings.Join([]string{
		fileStamp(dbPath),
		fileStamp(dbPath + "-wal"),
		fileStamp(memory.ResolveUserAliasesPath()),
	}, "|")
}

func fileStamp(path string) string {
	if strings.TrimSpace(path) == "" {
		return "missing"
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return "missing"
	}
	return fmt.Sprintf("%s:%d:%d", path, st.ModTime().UnixNano(), st.Size())
}

// loadUserAliases injects the private user_aliases.json entries into the exact
// tier and the entity alias lists. A missing or malformed file degrades
// silently to no private aliases.
func (idx *Index) loadUserAliases() {
	if idx == nil {
		return
	}
	for _, ua := range memory.LoadUserAliases() {
		key := NormalizeName(ua.Target)
		if key == "" || strings.TrimSpace(ua.Alias) == "" {
			continue
		}
		hits := idx.exact[key]
		if len(hits) == 0 {
			continue
		}
		lang := ua.Lang
		if lang == "" {
			lang = "zh"
		}
		seen := map[int64]bool{}
		for _, hit := range hits {
			if ua.Kind != "" && !strings.EqualFold(ua.Kind, hit.Kind) {
				continue
			}
			if seen[hit.EntityID] {
				continue
			}
			seen[hit.EntityID] = true
			if ent, ok := idx.entities[hit.EntityID]; ok {
				ent.Aliases = append(ent.Aliases, Alias{Text: ua.Alias, Lang: lang})
				idx.entities[hit.EntityID] = ent
			}
			idx.addExact(ua.Alias, Hit{
				EntityID: hit.EntityID, Kind: hit.Kind,
				CanonicalName: hit.CanonicalName, DisplayZH: hit.DisplayZH,
				MatchedAlias: ua.Alias, MatchedLang: lang,
			})
		}
	}
}

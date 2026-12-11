package memory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// UserAlias is one private alias mapping, isomorphic to seed_aliases.json.
type UserAlias struct {
	Alias   string `json:"alias"`
	Target  string `json:"target"`
	Kind    string `json:"kind,omitempty"`
	Lang    string `json:"lang,omitempty"`
	AddedAt string `json:"added_at,omitempty"`
}

const (
	maxAliasRunes    = 32
	maxTargetRunes   = 160
	maxAliasEntries  = 5000
	maxPrivateJSON   = 2 << 20
	defaultAliasLang = "zh"
)

// ErrTargetNotFound is returned when remember validates a target that does
// not exist in the public knowledge DB.
var ErrTargetNotFound = errors.New("memory: target entity not found")

// AliasTargetValidator verifies a canonical target before it is persisted.
type AliasTargetValidator func(target, kind string) (canonical string, found bool, err error)

var aliasCache struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	loaded  bool
	entries []UserAlias
}

// LoadUserAliases returns the private aliases, hot-reloading on mtime/size
// changes. A missing or malformed file degrades to an empty slice.
func LoadUserAliases() []UserAlias {
	aliasCache.mu.Lock()
	defer aliasCache.mu.Unlock()
	path := ResolveUserAliasesPath()
	if path == "" {
		resetAliasCacheLocked("")
		return nil
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		resetAliasCacheLocked(path)
		return nil
	}
	if aliasCache.loaded && path == aliasCache.path &&
		st.Size() == aliasCache.size && st.ModTime().Equal(aliasCache.modTime) {
		return append([]UserAlias(nil), aliasCache.entries...)
	}
	raw, err := readFileLimited(path, maxPrivateJSON)
	if err != nil {
		resetAliasCacheLocked(path)
		return nil
	}
	entries, err := parseUserAliases(raw)
	if err != nil {
		resetAliasCacheLocked(path)
		return nil
	}
	aliasCache.path = path
	aliasCache.modTime = st.ModTime()
	aliasCache.size = st.Size()
	aliasCache.entries = entries
	aliasCache.loaded = true
	return append([]UserAlias(nil), entries...)
}

// ResetUserAliasesCache drops the in-memory cache (tests/explicit reloads).
func ResetUserAliasesCache() {
	aliasCache.mu.Lock()
	defer aliasCache.mu.Unlock()
	resetAliasCacheLocked("")
}

func resetAliasCacheLocked(path string) {
	aliasCache.path = path
	aliasCache.entries = nil
	aliasCache.loaded = false
	aliasCache.size = -1
}

func parseUserAliases(raw []byte) ([]UserAlias, error) {
	var entries []UserAlias
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("memory: user_aliases.json: %w", err)
	}
	out := make([]UserAlias, 0, len(entries))
	for _, entry := range entries {
		entry.Alias = sanitizeLine(entry.Alias, maxAliasRunes)
		entry.Target = sanitizeLine(entry.Target, maxTargetRunes)
		entry.Kind = strings.ToLower(strings.TrimSpace(entry.Kind))
		entry.Lang = strings.TrimSpace(entry.Lang)
		if entry.Alias == "" || entry.Target == "" {
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}

// MatchUserAliases returns exact (case-insensitive) private alias hits for
// text, highest priority first. kind filter is optional.
func MatchUserAliases(text string, kinds []string) []UserAlias {
	q := strings.TrimSpace(text)
	if q == "" {
		return nil
	}
	out := []UserAlias{}
	for _, entry := range LoadUserAliases() {
		if !strings.EqualFold(entry.Alias, q) {
			continue
		}
		if len(kinds) > 0 && entry.Kind != "" && !containsFold(kinds, entry.Kind) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func containsFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), want) {
			return true
		}
	}
	return false
}

// MatchUserAliasesContained returns aliases embedded in a natural-language
// question ("大北极星货舱多大"), longest alias first. Single-rune aliases are
// ignored for containment to avoid noisy one-character matches.
func MatchUserAliasesContained(text string, kinds []string) []UserAlias {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	hits := []UserAlias{}
	for _, entry := range LoadUserAliases() {
		if len([]rune(entry.Alias)) < 2 {
			continue
		}
		if !strings.Contains(lower, strings.ToLower(entry.Alias)) {
			continue
		}
		if len(kinds) > 0 && entry.Kind != "" && !containsFold(kinds, entry.Kind) {
			continue
		}
		hits = append(hits, entry)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return len([]rune(hits[i].Alias)) > len([]rune(hits[j].Alias))
	})
	return hits
}

// AppendAlias validates, deduplicates and atomically persists one private
// alias. The file is locked for the whole read-modify-write cycle.
func AppendAlias(alias, target, kind, lang string) (UserAlias, error) {
	alias = sanitizeLine(alias, maxAliasRunes)
	target = sanitizeLine(target, maxTargetRunes)
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		kind = "ship"
	}
	lang = strings.TrimSpace(lang)
	if lang == "" {
		lang = defaultAliasLang
	}
	if alias == "" {
		return UserAlias{}, errors.New("memory: alias is required")
	}
	if target == "" {
		return UserAlias{}, errors.New("memory: target is required")
	}
	path := ResolveUserAliasesPath()
	if path == "" {
		return UserAlias{}, errors.New("memory: cannot resolve user_aliases.json path")
	}
	unlock, err := acquireLock(path)
	if err != nil {
		return UserAlias{}, err
	}
	defer unlock()
	entries, err := readAliasEntries(path)
	if err != nil {
		return UserAlias{}, err
	}
	entry := UserAlias{
		Alias: alias, Target: target, Kind: kind, Lang: lang,
		AddedAt: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
	}
	replaced := false
	for i := range entries {
		if strings.EqualFold(entries[i].Alias, alias) && strings.EqualFold(entries[i].Kind, kind) {
			entries[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		entries = append(entries, entry)
	}
	if len(entries) > maxAliasEntries {
		return UserAlias{}, fmt.Errorf("memory: too many aliases (max %d)", maxAliasEntries)
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return UserAlias{}, err
	}
	raw = append(raw, '\n')
	if len(raw) > maxPrivateJSON {
		return UserAlias{}, fmt.Errorf("memory: user_aliases.json exceeds %d bytes", maxPrivateJSON)
	}
	if err := atomicWriteFile(path, raw, 0o600); err != nil {
		return UserAlias{}, err
	}
	ResetUserAliasesCache()
	return entry, nil
}

func readAliasEntries(path string) ([]UserAlias, error) {
	raw, err := readFileLimited(path, maxPrivateJSON)
	if os.IsNotExist(err) {
		return []UserAlias{}, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := parseUserAliases(raw)
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// RememberAlias validates the target against the public DB before writing.
func RememberAlias(validate AliasTargetValidator, alias, target, kind, lang string) (UserAlias, error) {
	if validate != nil {
		canonical, found, err := validate(target, kind)
		if err != nil {
			return UserAlias{}, err
		}
		if !found || strings.TrimSpace(canonical) == "" {
			return UserAlias{}, fmt.Errorf("%w: %q (kind=%q)", ErrTargetNotFound, target, kind)
		}
		target = canonical
	}
	return AppendAlias(alias, target, kind, lang)
}

// DBValidator resolves a target canonical name (or existing alias) in the
// public knowledge DB. It is the validation half of `remember alias` and
// sc_remember; no private value is written when it fails.
func DBValidator(db *sql.DB) AliasTargetValidator {
	return func(target, kind string) (string, bool, error) {
		if db == nil {
			return "", false, errors.New("memory: database unavailable")
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return "", false, nil
		}
		query := `
			SELECT e.canonical_name
			FROM entities e
			WHERE (e.canonical_name = ? COLLATE NOCASE
			   OR EXISTS (SELECT 1 FROM aliases a WHERE a.entity_id = e.id AND a.alias = ? COLLATE NOCASE))`
		args := []any{target, target}
		if k := strings.TrimSpace(kind); k != "" {
			query += " AND e.kind = ?"
			args = append(args, strings.ToLower(k))
		}
		query += " ORDER BY CASE WHEN e.canonical_name = ? COLLATE NOCASE THEN 0 ELSE 1 END, e.id LIMIT 1"
		args = append(args, target)
		var canonical string
		err := db.QueryRow(query, args...).Scan(&canonical)
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return canonical, true, nil
	}
}

// sanitizeLine strips control characters/newlines and caps rune length.
func sanitizeLine(raw string, maxRunes int) string {
	var b strings.Builder
	for _, r := range raw {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteRune(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	text = strings.TrimLeft(text, "# ")
	rs := []rune(text)
	if maxRunes > 0 && len(rs) > maxRunes {
		text = string(rs[:maxRunes])
	}
	return strings.TrimSpace(text)
}

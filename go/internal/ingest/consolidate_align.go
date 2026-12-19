package ingest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// alignedGroup is one canonical entity after cleaning and cross-source merge.
type alignedGroup struct {
	ID            int64
	Kind          string
	Key           string
	Name          string
	DisplayZH     string
	PrimarySource string
	GameVersion   string
	Slug          string
	UUID          string
	Members       []stagedEntity
	Rules         map[srcKey]string
}

type droppedEntity struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Reason string `json:"reason"`
}

type mergeDecision struct {
	Kind      string
	SourceKey string
	TargetKey string
	Reason    string
}

type alignResult struct {
	Groups    []*alignedGroup
	BySrc     map[srcKey]*alignedGroup
	ByKey     map[string]int64 // kind + "/" + canonical_key -> entity id
	Dropped   []droppedEntity
	Merges    []mergeDecision
	Override  map[string]map[string]string
	Ambiguous []map[string]string
}

var kindSourceOrder = map[string][]string{
	"ship":           {"scw_api", "uex", "scmdb", "starcitizen_tools", "localization", "seed"},
	"commodity":      {"uex", "sccraft", "scw_blueprint", "scmdb", "localization"},
	"terminal":       {"uex", "scmdb"},
	"location":       {"scmdb", "uex", "localization"},
	"mission":        {"scmdb"},
	"blueprint":      {"sccraft", "scmdb", "scw_blueprint"},
	"blueprint_pool": {"scmdb"},
	"faction":        {"scmdb"},
	"item":           {"scw_items", "sccraft", "scmdb", "scw_blueprint"},
	"scope":          {"scmdb"},
	"cargo_pool":     {"scmdb"},
}

var defaultSourceOrder = []string{
	"scmdb", "sccraft", "scw_api", "uex", "scw_blueprint", "starcitizen_tools", "localization", "seed", "aliases", "unknown",
}

func kindSourceRank(kind, source string) int {
	order, ok := kindSourceOrder[kind]
	if !ok {
		order = defaultSourceOrder
	}
	for i, s := range order {
		if s == source {
			return i
		}
	}
	return len(order) + 1
}

type mergeOverride struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
}

type overrideFile struct {
	Merges            []mergeOverride `json:"merges"`
	KeepSeparateShort []string        `json:"keep_separate_short"`
}

func loadOverrides(opts ConsolidateOptions) (overrideFile, map[string]map[string]string, map[string]bool) {
	var file overrideFile
	root := opts.RepoRoot
	if root == "" {
		root, _ = os.Getwd()
	}
	raw, err := os.ReadFile(filepath.Join(root, "data", "entity_merge_overrides.json"))
	if err != nil {
		return file, map[string]map[string]string{}, map[string]bool{}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return overrideFile{}, map[string]map[string]string{}, map[string]bool{}
	}
	byKind := map[string]map[string]string{}
	for _, m := range file.Merges {
		kind := strings.TrimSpace(m.Kind)
		from := NormalizeCanonicalKey(kind, m.From)
		to := NormalizeCanonicalKey(kind, m.To)
		if kind == "" || from == "" || to == "" || from == to {
			continue
		}
		if byKind[kind] == nil {
			byKind[kind] = map[string]string{}
		}
		byKind[kind][from] = to
	}
	keep := map[string]bool{}
	for _, s := range file.KeepSeparateShort {
		if k := NormalizeCanonicalKey("ship", s); k != "" {
			keep[k] = true
		}
	}
	return file, byKind, keep
}

func loadMergeMap(tx *sql.Tx) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	rows, err := tx.Query("SELECT kind, source_key, target_key FROM entity_merge_map")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, from, to string
		if err := rows.Scan(&kind, &from, &to); err != nil {
			return out, err
		}
		if out[kind] == nil {
			out[kind] = map[string]string{}
		}
		out[kind][from] = to
	}
	return out, rows.Err()
}

func alignEntities(tx *sql.Tx, data stagedData, opts ConsolidateOptions, activeVer string) (*alignResult, error) {
	mergeMap, err := loadMergeMap(tx)
	if err != nil {
		return nil, err
	}
	_, overrides, keepSeparate := loadOverrides(opts)

	// Membership signal used to drop localization-only zombie entities.
	dataKeys := collectDataKeys(data)
	byKind := indexStagedByKind(data.Entities)

	res := &alignResult{
		BySrc:    map[srcKey]*alignedGroup{},
		ByKey:    map[string]int64{},
		Override: overrides,
	}
	zhBySrc := preferredZhAliases(data.Aliases)

	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		alignOneKind(kind, byKind[kind], mergeMap, overrides, keepSeparate, zhBySrc, dataKeys, activeVer, res)
	}

	if err := insertAlignedEntities(tx, res); err != nil {
		return nil, err
	}
	if err := writeMergeMap(tx, res.Merges); err != nil {
		return nil, err
	}
	return res, nil
}

func alignOneKind(kind string, variants map[string][]stagedEntity, mergeMap, overrides map[string]map[string]string, keepSeparate map[string]bool, zhBySrc map[srcKey]string, dataKeys map[srcKey]bool, activeVer string, res *alignResult) {
	keys := make([]string, 0, len(variants))
	for k := range variants {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	target, reason := resolveKindTargets(kind, keys, variants, mergeMap, overrides, keepSeparate, res)

	groups := map[string][]stagedEntity{}
	rules := map[string]map[srcKey]string{}
	for _, key := range keys {
		t := target[key]
		groups[t] = append(groups[t], variants[key]...)
		if rules[t] == nil {
			rules[t] = map[srcKey]string{}
		}
		for _, e := range variants[key] {
			rule := reason[key]
			if rule == "" {
				rule = "normalized_name"
			}
			rules[t][srcKey{e.Source, e.Kind, e.UID}] = rule
		}
		if t != key {
			res.Merges = append(res.Merges, mergeDecision{
				Kind: kind, SourceKey: key, TargetKey: t, Reason: reason[key],
			})
		}
	}

	groupKeys := make([]string, 0, len(groups))
	for k := range groups {
		groupKeys = append(groupKeys, k)
	}
	sort.Strings(groupKeys)
	for _, key := range groupKeys {
		if g := buildAlignedGroup(kind, key, groups[key], rules[key], zhBySrc, dataKeys, activeVer, res); g != nil {
			res.Groups = append(res.Groups, g)
		}
	}
}

func hasManufacturerPrefix(name string) bool {
	_, ok := ShipShortKey(name)
	return ok
}

func entityExtraUUID(e stagedEntity) string {
	text := strings.TrimSpace(e.Extra)
	if text == "" {
		return ""
	}
	if !strings.HasPrefix(text, "{") {
		return text // write-time staging stores the raw uuid directly
	}
	var extra map[string]any
	if err := json.Unmarshal([]byte(text), &extra); err != nil {
		return ""
	}
	return strings.TrimSpace(anyString(extra["uuid"]))
}

func anyString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// preferredZhAliases picks the best Chinese display name per staged entity:
// seed slang wins, then localization, then the shortest candidate.
func preferredZhAliases(aliases []stagedAlias) map[srcKey]string {
	type candidate struct {
		name   string
		source string
	}
	best := map[srcKey]candidate{}
	for _, a := range aliases {
		if a.Lang != "zh" || a.Alias == "" || a.Alias == a.EnName {
			continue
		}
		key := srcKey{a.Source, a.Kind, a.SourceUID}
		rank := 2
		switch a.Source {
		case "seed":
			rank = 0
		case "localization":
			rank = 1
		}
		cur, ok := best[key]
		if !ok || rank < sourceRankOf(cur.source) || (rank == sourceRankOf(cur.source) && len(a.Alias) < len(cur.name)) {
			best[key] = candidate{name: a.Alias, source: a.Source}
		}
	}
	out := map[srcKey]string{}
	for k, v := range best {
		out[k] = v.name
	}
	return out
}

func sourceRankOf(source string) int {
	switch source {
	case "seed":
		return 0
	case "localization":
		return 1
	default:
		return 2
	}
}

package query

import (
	"database/sql"
	"regexp"
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// RelationCue marks an explicit relation-traversal wording in the question,
// e.g. a commodity used by blueprints or a location that hosts missions.
type RelationCue struct {
	Active    bool
	RelType   string // blueprint_requires | mission_location | mission_spawns_ship | mission_reward_item
	Direction string // inbound | outbound | both
	EntityKey string // source entity bucket, e.g. commodity / location / faction
}

// ExtractedContext is the Stage 1 output of the routing pipeline: every entity
// resolved from the question (bucketed by kind) plus deterministic constraints
// and relation cues. It deliberately keeps the flat Entities list for callers
// that still rely on the legacy single-primary assumption.
type ExtractedContext struct {
	Question       string
	Entities       []map[string]any
	EntitiesByKind map[string][]map[string]any
	Constraints    map[string]any
	RelCue         RelationCue
	IsChitchat     bool
}

// canonicalEntityKinds is the fixed bucket order used by EntitiesByKind. Every
// key is initialized so callers can index the map without nil checks.
var canonicalEntityKinds = []string{
	"ship", "commodity", "terminal", "location", "faction",
	"blueprint", "item", "mission", "dictionary_term",
}

var (
	filterIntentRE        = regexp.MustCompile(`(?i)(有哪些|哪些|哪艘|哪款|什么船|什么飞船|推荐|筛选|找一?[艘个款]|列举|列表|条件|以内|以上|以下|最便宜|最贵|最大|最高|最低|适合|能买|可以买|可买|能共享|可共享|任务列表|蓝图列表)`)
	staticAttributeRE     = regexp.MustCompile(`(?i)(货舱|载货量?|舱容|厂家|制造商|参数|多大|多少|多重|质量|火力|尺寸|长度|速度|血量|护盾|dps|specs?)`)
	dictionaryLookupCueRE = regexp.MustCompile(`(?i)(是什么|叫什么|英文|中文|名字|术语|什么意思|怎么读|翻译|what\s+is|what's|means?)`)
)

// ExtractContext resolves every entity in the question, buckets it by kind,
// and extracts deterministic filter/relation hints. It is the shared Stage 1
// for RouteClassify and any future callers; QueryPlan keeps its legacy output
// shape for characterization compatibility.
func ExtractContext(db *sql.DB, question, hintEntity string) (ExtractedContext, error) {
	q := strings.TrimSpace(question)
	ents, err := resolveEntities(db, hintEntity, q)
	if err != nil {
		return ExtractedContext{}, err
	}
	return buildExtractedContext(db, q, ents)
}

// buildExtractedContext runs Stage 1 over an already-resolved entity list.
// RouteClassify passes QueryPlan's entities here so a single sc_ask does not
// resolve the same question twice.
func buildExtractedContext(db *sql.DB, q string, ents []map[string]any) (ExtractedContext, error) {
	b := newContextBuilder()
	for _, e := range ents {
		b.addExisting(e)
	}

	cue := detectRelationCue(q, b.buckets)
	if err := enrichContextEntities(db, q, b, cue); err != nil {
		return ExtractedContext{}, err
	}
	if err := enrichLocationScopeEntities(db, q, b); err != nil {
		return ExtractedContext{}, err
	}
	if !hasCanonicalBuckets(b.buckets) {
		if err := addEmbeddedDictionaryTerms(db, q, b); err != nil {
			return ExtractedContext{}, err
		}
	}

	constraints := extractConstraints(q)
	enrichConstraintsFromSearch(db, q, constraints)
	ctx := ExtractedContext{
		Question:       q,
		Entities:       b.entities,
		EntitiesByKind: b.buckets,
		Constraints:    constraints,
		IsChitchat:     IsChitchat(q) && len(b.entities) == 0,
	}
	ctx.RelCue = detectRelationCue(q, ctx.EntitiesByKind)
	if err := fillDictionaryDetails(db, ctx.Entities); err != nil {
		return ExtractedContext{}, err
	}
	return ctx, nil
}

type contextBuilder struct {
	entities []map[string]any
	buckets  map[string][]map[string]any
	seen     map[string]bool
}

func newContextBuilder() *contextBuilder {
	return &contextBuilder{
		entities: []map[string]any{},
		buckets:  emptyKindBuckets(),
		seen:     map[string]bool{},
	}
}

func emptyKindBuckets() map[string][]map[string]any {
	out := make(map[string][]map[string]any, len(canonicalEntityKinds)+2)
	for _, kind := range canonicalEntityKinds {
		out[kind] = []map[string]any{}
	}
	return out
}

func (b *contextBuilder) addExisting(e map[string]any) {
	key := entityDedupeKey(e)
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	b.entities = append(b.entities, e)
	kind := anyx.String(e["kind"])
	if kind == "" {
		return
	}
	b.buckets[kind] = append(b.buckets[kind], e)
}

func (b *contextBuilder) addResolved(m map[string]any) {
	key := entityDedupeKey(m)
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	brief := entityBrief(m)
	b.entities = append(b.entities, brief)
	kind := anyx.String(brief["kind"])
	if kind == "" {
		return
	}
	b.buckets[kind] = append(b.buckets[kind], brief)
}

func (b *contextBuilder) addFirstKind(db *sql.DB, token, kind string) (bool, error) {
	hits, err := ResolveNameByKinds(db, token, []string{kind})
	if err != nil {
		return false, err
	}
	for _, m := range hits {
		if anyx.String(m["kind"]) == kind {
			b.addResolved(m)
			return true, nil
		}
	}
	return false, nil
}

func entityDedupeKey(m map[string]any) string {
	if id := asInt64(m["id"]); id != 0 {
		return "id:" + strconv.FormatInt(id, 10)
	}
	return anyx.String(m["kind"]) + "|" + strings.ToLower(anyx.String(m["canonical_name"]))
}

func hasCanonicalBuckets(buckets map[string][]map[string]any) bool {
	for _, kind := range canonicalEntityKinds {
		if kind == "dictionary_term" {
			continue
		}
		if len(buckets[kind]) > 0 {
			return true
		}
	}
	return false
}

// enrichContextEntities re-ranks a token through ResolveNameByKinds when the
// question wording strongly implies a target kind (prices -> commodity/terminal,
// loadout/ship stats -> ship, blueprints -> blueprint). Inbound material ->
// blueprint questions must not be resolved as blueprint names.
func enrichContextEntities(db *sql.DB, q string, b *contextBuilder, cue RelationCue) error {
	priceCtx := pricesRE.MatchString(q) || buyRE.MatchString(q) || sellRE.MatchString(q)
	shipCtx := loadoutRE.MatchString(q) || shipShopRE.MatchString(q) ||
		shipBuyAskRE.MatchString(q) || staticAttributeRE.MatchString(q)
	blueprintCtx := blueprintCtxRE.MatchString(q) &&
		!(cue.Active && cue.RelType == "blueprint_requires")
	// 「Checkmate 周围有什么任务」 can resolve "Checkmate" through an alias that
	// points at a terminal (Admin - Checkmate) while the mission_location graph
	// targets the location entity. Resolve the location kind explicitly so the
	// relation query is anchored on the right node.
	missionCtx := missionLocationCueRE.MatchString(q)

	if !priceCtx && !shipCtx && !blueprintCtx && !missionCtx {
		return nil
	}
	tokens := append(extractShortcodes(q), extractNameTokens(q)...)
	for _, tok := range tokens {
		if priceCtx && len(b.buckets["commodity"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "commodity"); err != nil {
				return err
			}
		}
		if priceCtx && len(b.buckets["terminal"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "terminal"); err != nil {
				return err
			}
		}
		// 「黄金在 Area18 什么价」: Area18 is a location entity while its
		// terminals are named "… Area 18". Fall back to the location bucket so
		// sc_terminal_prices can still bind through $r_location.
		if priceCtx && len(b.buckets["terminal"]) == 0 && len(b.buckets["location"]) == 0 {
			added, err := b.addFirstKind(db, tok, "location")
			if err != nil {
				return err
			}
			if !added {
				if _, err := b.addFirstKind(db, splitAlphaDigits(tok), "location"); err != nil {
					return err
				}
			}
		}
		if missionCtx && len(b.buckets["location"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "location"); err != nil {
				return err
			}
		}
		if shipCtx && len(b.buckets["ship"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "ship"); err != nil {
				return err
			}
		}
		if blueprintCtx && len(b.buckets["blueprint"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "blueprint"); err != nil {
				return err
			}
		}
	}
	return nil
}

// enrichLocationScopeEntities resolves the location/terminal scope of listing
// questions. Exact aliases can point at an unrelated mission (the live DB maps
// alias Area18 -> Tutorial_Part1_Area18), which would otherwise hide the real
// location entity from EntitiesByKind.
func enrichLocationScopeEntities(db *sql.DB, q string, b *contextBuilder) error {
	if !locationTypeRE.MatchString(q) && !terminalTypeRE.MatchString(q) {
		return nil
	}
	if len(b.buckets["location"]) > 0 && len(b.buckets["terminal"]) > 0 {
		return nil
	}
	tokens := append(extractShortcodes(q), extractNameTokens(q)...)
	for _, tok := range tokens {
		if len(b.buckets["location"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "location"); err != nil {
				return err
			}
		}
		if len(b.buckets["terminal"]) == 0 {
			if _, err := b.addFirstKind(db, tok, "terminal"); err != nil {
				return err
			}
		}
	}
	return nil
}

// splitAlphaDigits inserts a space between a leading word and trailing digits
// ("Area18" -> "Area 18"), matching the terminal naming convention.
func splitAlphaDigits(s string) string {
	s = strings.TrimSpace(s)
	for i := 1; i < len(s); i++ {
		prev, cur := s[i-1], s[i]
		if prev >= 'A' && prev <= 'Z' || prev >= 'a' && prev <= 'z' {
			if cur >= '0' && cur <= '9' {
				return s[:i] + " " + s[i:]
			}
		}
	}
	return s
}

// addEmbeddedDictionaryTerms is the loc_dictionary fallback for Chinese terms
// embedded in a longer question (e.g. 「测试爆能枪是什么」). It only runs when
// no canonical entity matched and the wording looks like a term lookup.
func addEmbeddedDictionaryTerms(db *sql.DB, q string, b *contextBuilder) error {
	if q == "" || !dictionaryLookupCueRE.MatchString(q) {
		return nil
	}
	rows, err := db.Query(`
		SELECT en_name, zh_name, kind_hint
		FROM loc_dictionary
		WHERE (length(trim(zh_name)) >= 2 AND ? LIKE '%' || zh_name || '%')
		   OR (length(trim(en_name)) >= 3 AND ? LIKE '%' || en_name || '%' COLLATE NOCASE)
		ORDER BY length(zh_name) DESC, length(en_name) DESC, en_name
		LIMIT 10
	`, q, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return err
	}
	for _, r := range items {
		en := anyx.String(r["en_name"])
		zh := anyx.String(r["zh_name"])
		matched, lang := en, "en"
		if zh != "" && strings.Contains(strings.ToLower(q), strings.ToLower(zh)) {
			matched, lang = zh, "zh"
		}
		b.addResolved(map[string]any{
			"id":             nil,
			"kind":           "dictionary_term",
			"kind_hint":      r["kind_hint"],
			"canonical_name": en,
			"display_zh":     zh,
			"matched_alias":  matched,
			"matched_lang":   lang,
			"dictionary":     true,
			"game_version":   "localization",
			"sources":        "localization",
		})
	}
	return nil
}

func fillDictionaryDetails(db *sql.DB, ents []map[string]any) error {
	for _, e := range ents {
		if anyx.String(e["kind"]) != "dictionary_term" {
			continue
		}
		en := anyx.String(e["canonical_name"])
		if en == "" {
			continue
		}
		var hint, zh string
		err := db.QueryRow(`
			SELECT kind_hint, zh_name FROM loc_dictionary
			WHERE en_name = ? COLLATE NOCASE
			ORDER BY id LIMIT 1
		`, en).Scan(&hint, &zh)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		e["kind_hint"] = hint
		e["display_zh"] = zh
		e["dictionary"] = true
	}
	return nil
}

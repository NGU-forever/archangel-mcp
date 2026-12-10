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
	minCargoSuffixRE  = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*SCU\s*(?:以上|及以上|\+|起|至少)`)
	minCargoAtLeastRE = regexp.MustCompile(`(?i)(?:至少|最少|不低于)\s*(\d+(?:\.\d+)?)\s*SCU`)
	minCargoHoldRE    = regexp.MustCompile(`(?i)货舱\s*(?:大于等于|大于|不低于|至少|>=?|≥)\s*(\d+(?:\.\d+)?)`)

	maxPriceSuffixRE   = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(百万|万|w|m)\s*(?:aUEC|uec|信用点)?\s*(?:以内|以下|之内|内|预算|左右)`)
	maxPriceCurrencyRE = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(?:aUEC|uec|信用点)\s*(?:以内|以下|之内|内)`)
	maxPriceBudgetRE   = regexp.MustCompile(`(?i)(?:预算|价格|售价|买价|不超过|低于|少于)\s*(?:在|为|是)?\s*(\d+(?:\.\d+)?)\s*(百万|万|w|m)?\s*(?:aUEC|uec|信用点)?\s*(?:以内|以下|之内|内|左右)?`)

	maxCraftSuffixRE = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(分钟|分|min|minutes?|秒|s|sec|seconds?)\s*(?:以内|以下|之内|内)`)
	maxCraftPrefixRE = regexp.MustCompile(`(?i)(?:耗时|制作时间|制造时间|craft\s*time)\s*(?:在|为)?\s*(\d+(?:\.\d+)?)\s*(分钟|分|min|minutes?|秒|s|sec|seconds?)`)

	buyableOnlyRE = regexp.MustCompile(`(?i)(游戏(?:内|里)(?:能|可|可以)?(?:买|购买|买到)|aUEC\s*买|商店(?:能|可|可以)?买|可购买|\bbuyable\b|能买(?:到)?)`)

	terminalTypeRE = regexp.MustCompile(`(?i)(终端|交易点|买点|卖点|terminal|\btdd\b)`)
	locationTypeRE = regexp.MustCompile(`(?i)(空间站|城市|前哨|地点|位置|着陆区|location|station|city|outpost)`)

	sortByPriceRE  = regexp.MustCompile(`(?i)(最便宜|价格最低|低价|按价格|buy\s*price)`)
	sortByCargoRE  = regexp.MustCompile(`(?i)(货舱最大|能装|按货舱|载货最大|cargo)`)
	sortByCraftRE  = regexp.MustCompile(`(?i)(最快|时间最短|耗时最短|craft\s*time)`)
	sortByRewardRE = regexp.MustCompile(`(?i)(奖励最高|收益最高|报酬最高|最赚钱|reward)`)

	wantsMaterialsRE     = regexp.MustCompile(`(?i)(材料|配方|制造|制作|做一把|成本|craft|materials?|ingredients?)`)
	canBeSharedRE        = regexp.MustCompile(`(?i)(可共享|能共享|共享任务|可分享|can\s*be\s*shared|shareable)`)
	hasBlueprintRewardRE = regexp.MustCompile(`(?i)(蓝图奖励|奖励.*蓝图|给蓝图|掉落蓝图|掉蓝图|blueprint\s*reward|has_blueprint)`)

	blueprintInboundCueRE = regexp.MustCompile(`(?i)(用来造|能造什么|能造出|哪些蓝图|什么蓝图需要|需要什么蓝图|用到|用于制造|可以制造|能制造|制造哪些蓝图|造什么|what\s+blueprints?|used\s+to\s+craft|craft(?:ed)?\s+from)`)
	missionLocationCueRE  = regexp.MustCompile(`(?i)(周围|附近|周边|能接|可接|有什么任务|任务有哪些|能接到什么任务|附近有什么|周边任务|local\s+missions?)`)
	missionSpawnCueRE     = regexp.MustCompile(`(?i)(刷什么船|什么敌舰|敌舰|敌船|敌人|敌机|刷怪|什么敌人|spawns?\s+ships?|enemy\s+ships?)`)

	filterIntentRE = regexp.MustCompile(`(?i)(有哪些|哪些|哪艘|哪款|什么船|什么飞船|推荐|筛选|找一?[艘个款]|列举|列表|条件|以内|以上|以下|最便宜|最贵|最大|最高|最低|适合|能买|可以买|可买|能共享|可共享|任务列表|蓝图列表)`)

	staticAttributeRE = regexp.MustCompile(`(?i)(货舱|载货量?|舱容|厂家|制造商|参数|多大|多少|多重|质量|火力|尺寸|长度|速度|血量|护盾|dps|specs?)`)

	dictionaryLookupCueRE = regexp.MustCompile(`(?i)(是什么|叫什么|英文|中文|名字|术语|什么意思|怎么读|翻译|what\s+is|what's|means?)`)
)

var systemConstraintREs = []struct {
	re  *regexp.Regexp
	key string
}{
	{regexp.MustCompile(`(?i)\bstanton\b|斯坦顿`), "stanton"},
	{regexp.MustCompile(`(?i)\bpyro\b|派罗`), "pyro"},
	{regexp.MustCompile(`(?i)\bnyx\b|尼克斯`), "nyx"},
}

var manufacturerConstraintREs = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`(?i)crusader|十字军|\bcrus\b`), "Crusader"},
	{regexp.MustCompile(`(?i)anvil|铁砧|\banvl\b`), "Anvil"},
	{regexp.MustCompile(`(?i)aegis|圣盾|\baegs\b`), "Aegis"},
	{regexp.MustCompile(`(?i)drake|德雷克|\bdrak\b`), "Drake"},
	{regexp.MustCompile(`(?i)\borigin\b|原点|\borig\b`), "Origin"},
	{regexp.MustCompile(`(?i)\brsi\b|roberts\s*space|银河`), "RSI"},
	{regexp.MustCompile(`(?i)\bmisc\b|杂项`), "MISC"},
	{regexp.MustCompile(`(?i)\bargo\b|南船`), "Argo"},
	{regexp.MustCompile(`(?i)consolidated\s*outland|联合外域|\bcnou\b`), "Consolidated Outland"},
}

var careerConstraintREs = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`(?i)运输|货船|货运|跑商|运货|freight|cargo\s*ship|\btransport\b`), "Cargo"},
	{regexp.MustCompile(`(?i)战斗|轻战|战机|格斗|combat|fighter`), "Combat"},
	{regexp.MustCompile(`(?i)采矿|挖矿|mining`), "Mining"},
	{regexp.MustCompile(`(?i)探索|勘探|exploration`), "Exploration"},
	{regexp.MustCompile(`(?i)竞速|racing`), "Racing"},
	{regexp.MustCompile(`(?i)打捞|salvage`), "Salvage"},
	{regexp.MustCompile(`(?i)客运|载客|passenger`), "Passenger"},
	{regexp.MustCompile(`(?i)医疗|救援|medical`), "Medical"},
}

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

	ctx := ExtractedContext{
		Question:       q,
		Entities:       b.entities,
		EntitiesByKind: b.buckets,
		Constraints:    extractConstraints(q),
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

func detectRelationCue(q string, buckets map[string][]map[string]any) RelationCue {
	hasCommodity := len(buckets["commodity"]) > 0
	hasItem := len(buckets["item"]) > 0
	if (hasCommodity || hasItem) && blueprintInboundCueRE.MatchString(q) {
		key := "commodity"
		if !hasCommodity {
			key = "item"
		}
		return RelationCue{
			Active: true, RelType: "blueprint_requires",
			Direction: "inbound", EntityKey: key,
		}
	}

	hasLocation := len(buckets["location"]) > 0
	hasTerminal := len(buckets["terminal"]) > 0
	if (hasLocation || hasTerminal) && missionLocationCueRE.MatchString(q) {
		key := "location"
		if !hasLocation {
			key = "terminal"
		}
		return RelationCue{
			Active: true, RelType: "mission_location",
			Direction: "inbound", EntityKey: key,
		}
	}

	hasFaction := len(buckets["faction"]) > 0
	hasMission := len(buckets["mission"]) > 0
	if (hasFaction || hasMission) && missionSpawnCueRE.MatchString(q) {
		key := "faction"
		if !hasFaction {
			key = "mission"
		}
		return RelationCue{
			Active: true, RelType: "mission_spawns_ship",
			Direction: "outbound", EntityKey: key,
		}
	}
	return RelationCue{}
}

func extractConstraints(q string) map[string]any {
	out := map[string]any{}

	if v, ok := firstNumberMatch(q, minCargoSuffixRE); ok {
		out["min_cargo_scu"] = v
	} else if v, ok := firstNumberMatch(q, minCargoAtLeastRE); ok {
		out["min_cargo_scu"] = v
	} else if v, ok := firstNumberMatch(q, minCargoHoldRE); ok {
		out["min_cargo_scu"] = v
	}

	if v, ok := firstPriceMatch(q, maxPriceSuffixRE); ok {
		out["max_price"] = v
	} else if v, ok := firstPriceMatch(q, maxPriceCurrencyRE); ok {
		out["max_price"] = v
	} else if v, ok := firstPriceMatch(q, maxPriceBudgetRE); ok {
		out["max_price"] = v
	}

	if v, ok := firstCraftSecondsMatch(q, maxCraftSuffixRE); ok {
		out["max_craft_seconds"] = v
	} else if v, ok := firstCraftSecondsMatch(q, maxCraftPrefixRE); ok {
		out["max_craft_seconds"] = v
	}

	if buyableOnlyRE.MatchString(q) {
		out["buyable_only"] = true
	}
	for _, s := range systemConstraintREs {
		if s.re.MatchString(q) {
			out["system"] = s.key
			break
		}
	}
	for _, m := range manufacturerConstraintREs {
		if m.re.MatchString(q) {
			out["manufacturer"] = m.name
			break
		}
	}
	for _, c := range careerConstraintREs {
		if c.re.MatchString(q) {
			out["career"] = c.name
			break
		}
	}
	if lt := extractLocationType(q); lt != "" {
		out["location_type"] = lt
	}
	if sb := extractSortBy(q); sb != "" {
		out["sort_by"] = sb
	}
	if wantsMaterialsRE.MatchString(q) {
		out["wants_materials"] = true
	}
	if canBeSharedRE.MatchString(q) {
		out["can_be_shared"] = true
	}
	if hasBlueprintRewardRE.MatchString(q) {
		out["has_blueprint_reward"] = true
	}
	if pricesRE.MatchString(q) || buyRE.MatchString(q) || sellRE.MatchString(q) {
		out["side"] = priceSide(q)
	}
	return out
}

func firstNumberMatch(q string, re *regexp.Regexp) (float64, bool) {
	m := re.FindStringSubmatch(q)
	if len(m) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func firstPriceMatch(q string, re *regexp.Regexp) (float64, bool) {
	m := re.FindStringSubmatch(q)
	if len(m) < 2 {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	mult := 1.0
	if len(m) > 2 {
		switch strings.ToLower(strings.TrimSpace(m[2])) {
		case "百万", "m":
			mult = 1e6
		case "万", "w":
			mult = 1e4
		}
	}
	return n * mult, true
}

func firstCraftSecondsMatch(q string, re *regexp.Regexp) (float64, bool) {
	m := re.FindStringSubmatch(q)
	if len(m) < 3 {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	unit := strings.ToLower(strings.TrimSpace(m[2]))
	switch {
	case strings.HasPrefix(unit, "分"), strings.HasPrefix(unit, "min"):
		return n * 60, true
	default:
		return n, true
	}
}

func extractLocationType(q string) string {
	terminal := terminalTypeRE.MatchString(q)
	location := locationTypeRE.MatchString(q)
	// 「地点和交易终端」「空间站和终端」ask for both kinds. Returning one of
	// them would filter the other out of sc_locations, so leave the type unset.
	if terminal && location {
		return ""
	}
	if terminal {
		return "terminal"
	}
	if location {
		return "location"
	}
	return ""
}

// hasLocationListingCue reports wording that enumerates locations/terminals.
// It lets a location-scoped question stay an AttributeFilter even when
// extractLocationType deliberately returned "" for a mixed location+terminal
// list question.
func hasLocationListingCue(q string, constraints map[string]any) bool {
	if terminalTypeRE.MatchString(q) && locationTypeRE.MatchString(q) {
		return true
	}
	if _, ok := constraints["location_type"]; ok {
		return true
	}
	return filterIntentRE.MatchString(q) &&
		(terminalTypeRE.MatchString(q) || locationTypeRE.MatchString(q))
}

func extractSortBy(q string) string {
	switch {
	case sortByPriceRE.MatchString(q):
		return "min_buy_price"
	case sortByCargoRE.MatchString(q):
		return "cargo_scu"
	case sortByCraftRE.MatchString(q):
		return "craft_time"
	case sortByRewardRE.MatchString(q):
		return "reward_uec"
	default:
		return ""
	}
}

package query

import (
	"regexp"
	"strconv"
	"strings"
)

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

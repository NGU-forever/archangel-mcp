package mcp

// Typed MCP tool inputs — go-sdk derives JSON Schema from these structs.

type ResolveNameIn struct {
	Text string `json:"text" jsonschema:"Chinese/English/slang name to resolve"`
	Kind string `json:"kind,omitempty" jsonschema:"Optional entity kind filter (ship/commodity/terminal/location/faction/blueprint/item)"`
}

type BestPricesIn struct {
	Commodity string  `json:"commodity,omitempty" jsonschema:"Commodity name (CN/EN/alias); optional when terminal is provided"`
	Terminal  string  `json:"terminal,omitempty" jsonschema:"Optional terminal/shop display name; lists that terminal's prices when commodity is omitted, or filters commodity prices at that terminal"`
	Side      string  `json:"side,omitempty" jsonschema:"buy or sell; default sell (terminal-only mode lists both when omitted)"`
	System    string  `json:"system,omitempty" jsonschema:"Optional star system filter (Stanton/Pyro/Nyx or 中文)"`
	Location  string  `json:"location,omitempty" jsonschema:"Optional planet/location subtree filter (Crusader / 十字军 rolls up all child terminals via ancestry_path)"`
	Limit     int     `json:"limit,omitempty" jsonschema:"Max rows; default 10"`
	CargoSCU  float64 `json:"cargo_scu,omitempty" jsonschema:"Optional cargo capacity in SCU; computes trade_profit in meta"`
	MaxBudget float64 `json:"max_budget,omitempty" jsonschema:"Optional capital budget in aUEC; caps affordable SCU in trade_profit"`
}

type TerminalPricesIn struct {
	Terminal string `json:"terminal" jsonschema:"Terminal / shop display name"`
	Side     string `json:"side,omitempty" jsonschema:"Optional buy or sell filter"`
}

type DataFreshnessIn struct {
	Source string `json:"source,omitempty" jsonschema:"Optional ingest source filter (uex/scmdb/wiki/...)"`
}

type EntityFactsIn struct {
	NameOrID string `json:"name_or_id" jsonschema:"Entity name, alias, or numeric id"`
	Detail   string `json:"detail,omitempty" jsonschema:"compact (default) or full"`
}

type LocationsIn struct {
	Query        string `json:"query,omitempty" jsonschema:"Optional location name substring"`
	System       string `json:"system,omitempty" jsonschema:"Optional star system filter"`
	LocationType string `json:"location_type,omitempty" jsonschema:"Optional location type filter"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Max rows; default 20"`
}

type SearchDocsIn struct {
	Query string `json:"query" jsonschema:"Wiki/doc search terms"`
	Limit int    `json:"limit,omitempty" jsonschema:"Max snippets; default 5"`
}

type ListMissionsIn struct {
	Faction     string `json:"faction,omitempty" jsonschema:"Faction / contractor name"`
	RankKeyword string `json:"rank_keyword,omitempty" jsonschema:"Rank or activity keyword (English preferred)"`
	System      string `json:"system,omitempty" jsonschema:"Optional star system filter"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max rows; default 50"`
}

type QueryPlanIn struct {
	Question   string `json:"question" jsonschema:"User question"`
	HintEntity string `json:"hint_entity,omitempty" jsonschema:"Optional entity hint"`
}

type AnswerIn struct {
	Question    string `json:"question" jsonschema:"User question"`
	DetailLevel string `json:"detail_level,omitempty" jsonschema:"brief (default) or full"`
	HintEntity  string `json:"hint_entity,omitempty" jsonschema:"Optional entity hint"`
}

type EmptyIn struct{}

type RouteIn struct {
	Question    string         `json:"question" jsonschema:"User question"`
	Primary     string         `json:"primary,omitempty" jsonschema:"Router primary from sc_intents"`
	Slots       map[string]any `json:"slots,omitempty" jsonschema:"Slot key-value object"`
	SlotsJSON   string         `json:"slots_json,omitempty" jsonschema:"Optional JSON string form of slots (legacy)"`
	ReplanCount int            `json:"replan_count,omitempty" jsonschema:"Replan attempt count; default 0"`
}

type WorkerRunIn struct {
	Plan     map[string]any `json:"plan,omitempty" jsonschema:"DAG plan object from sc_route data"`
	PlanJSON string         `json:"plan_json,omitempty" jsonschema:"Optional JSON string form of plan (legacy)"`
}

type AskIn struct {
	Question    string         `json:"question" jsonschema:"User question (natural language)"`
	Entities    []string       `json:"entities,omitempty" jsonschema:"Optional entity names/aliases resolved by the host. Pass 2-4 same-type entities for a comparison, or the pronoun target in multi-turn chat."`
	Intent      string         `json:"intent,omitempty" jsonschema:"Optional high-level intent: lookup | filter | compare | trade_plan | blueprint_chain | mission_lookup | guide"`
	Constraints map[string]any `json:"constraints,omitempty" jsonschema:"Optional structured filters/budget: min_cargo_scu, max_budget, system, manufacturer, exclude_manufacturer, career, buyable_only, exclude_illegal, round_trip"`
	Format      string         `json:"format,omitempty" jsonschema:"Response format: markdown (default, token-efficient fact sheet) or json"`
	Primary     string         `json:"primary,omitempty" jsonschema:"Optional primary override. Valid values: trade, trade_route, ship_stats, ship_buy, mission_rep, mission_money, blueprint, crafting, loadout, mining, bug_tip, client_help, howto, earn_meta, pledge_meta, event_guide, lore_docs, patch_live, other"`
	Slots       map[string]any `json:"slots,omitempty" jsonschema:"Optional slot overrides"`
	SlotsJSON   string         `json:"slots_json,omitempty" jsonschema:"Legacy JSON string form of slots"`
	DetailLevel string         `json:"detail_level,omitempty" jsonschema:"brief (default) or full"`
	TraceLevel  string         `json:"trace_level,omitempty" jsonschema:"none, compact (default), or full"`
}
type QueryRelationsIn struct {
	Entity     string `json:"entity" jsonschema:"Entity name/alias/id"`
	EntityKind string `json:"entity_kind,omitempty" jsonschema:"Optional source entity kind (ship/commodity/terminal/location/faction/blueprint/item)"`
	RelType    string `json:"rel_type,omitempty" jsonschema:"Optional relation type filter"`
	Direction  string `json:"direction,omitempty" jsonschema:"outbound | inbound | both (default both)"`
	System     string `json:"system,omitempty" jsonschema:"Optional star system filter"`
	Location   string `json:"location,omitempty" jsonschema:"Optional location subtree filter (ancestry_path rollup)"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Max rows; default 25"`
}

type FilterEntitiesIn struct {
	Kind                string   `json:"kind" jsonschema:"ship | mission | blueprint | location | item"`
	Query               string   `json:"query,omitempty" jsonschema:"Optional name substring for kind=location (absorbs sc_locations.query); also a mission keyword fallback"`
	LocationType        string   `json:"location_type,omitempty" jsonschema:"Optional location type filter for kind=location (location/terminal or LandingZone/Station/...)"`
	Faction             string   `json:"faction,omitempty" jsonschema:"Optional faction/contractor filter for kind=mission (absorbs sc_list_missions.faction)"`
	RankKeyword         string   `json:"rank_keyword,omitempty" jsonschema:"Optional rank/activity keyword for kind=mission (absorbs sc_list_missions.rank_keyword)"`
	Manufacturer        string   `json:"manufacturer,omitempty" jsonschema:"Manufacturer filter (ships)"`
	ExcludeManufacturer string   `json:"exclude_manufacturer,omitempty" jsonschema:"Exclude a manufacturer (ships)"`
	System              string   `json:"system,omitempty" jsonschema:"Star system filter"`
	Career              string   `json:"career,omitempty" jsonschema:"Career/role filter"`
	MinCargoSCU         *float64 `json:"min_cargo_scu,omitempty" jsonschema:"Min cargo SCU (ships)"`
	MaxPrice            *float64 `json:"max_price,omitempty" jsonschema:"Max in-game aUEC buy price / max craft seconds"`
	BuyableOnly         bool     `json:"buyable_only,omitempty" jsonschema:"Only in-game buyable ships"`
	SortBy              string   `json:"sort_by,omitempty" jsonschema:"cargo_scu | min_buy_price | reward_uec | craft_time | size"`
	ItemType            string   `json:"item_type,omitempty" jsonschema:"Item type for kind=item: Shield | QuantumDrive | PowerPlant | Cooler | ShipWeapon | FPSWeapon | Armor | MiningLaser | Gadget"`
	Size                *int     `json:"size,omitempty" jsonschema:"Component size for kind=item (S0..S10)"`
	Grade               string   `json:"grade,omitempty" jsonschema:"Item grade A/B/C/D (kind=item)"`
	Class               string   `json:"class,omitempty" jsonschema:"Item class Military/Stealth/Industrial/Civilian/Competition (kind=item)"`
	Limit               int      `json:"limit,omitempty" jsonschema:"Max rows; default 20"`
}

type BlueprintChainIn struct {
	Blueprint string `json:"blueprint" jsonschema:"Blueprint or crafted item name"`
}

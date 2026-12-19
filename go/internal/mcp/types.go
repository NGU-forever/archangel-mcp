package mcp

// Typed MCP tool inputs — go-sdk derives JSON Schema from these structs.

type MechanicsIn struct {
	Topic       string `json:"topic,omitempty" jsonschema:"Optional exact mechanics topic; use query for free-text keyword search"`
	Query       string `json:"query,omitempty" jsonschema:"Natural-language keywords to match mechanics causal cards"`
	IncludeDocs bool   `json:"include_docs,omitempty" jsonschema:"Include local Wiki/doc snippets (default false to save tokens)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max mechanics cards to return; default 2, max 3"`
}

type EntityFactsIn struct {
	NameOrID string `json:"name_or_id" jsonschema:"Entity name, alias, or numeric id"`
	Kind     string `json:"kind,omitempty" jsonschema:"Optional entity kind filter (ship/commodity/terminal/location/faction/blueprint/blueprint_pool/item/mission)"`
	Detail   string `json:"detail,omitempty" jsonschema:"compact (default) or full"`
}

type FilterEntitiesIn struct {
	Kind                string   `json:"kind" jsonschema:"ship | mission | blueprint | location | item"`
	Query               string   `json:"query,omitempty" jsonschema:"Optional name substring for kind=location or mission keyword fallback"`
	LocationType        string   `json:"location_type,omitempty" jsonschema:"Optional location type filter for kind=location (location/terminal or LandingZone/Station/...)"`
	Faction             string   `json:"faction,omitempty" jsonschema:"Optional faction/contractor filter for kind=mission"`
	RankKeyword         string   `json:"rank_keyword,omitempty" jsonschema:"Optional rank/activity keyword for kind=mission"`
	Manufacturer        string   `json:"manufacturer,omitempty" jsonschema:"Manufacturer filter (ships)"`
	ExcludeManufacturer string   `json:"exclude_manufacturer,omitempty" jsonschema:"Exclude a manufacturer (ships)"`
	System              string   `json:"system,omitempty" jsonschema:"Star system filter"`
	Career              string   `json:"career,omitempty" jsonschema:"Career/role filter"`
	MinCargoSCU         *float64 `json:"min_cargo_scu,omitempty" jsonschema:"Min cargo SCU (ships)"`
	MaxPrice            *float64 `json:"max_price,omitempty" jsonschema:"Max in-game aUEC buy price / max craft seconds"`
	BuyableOnly         bool     `json:"buyable_only,omitempty" jsonschema:"Only in-game buyable ships"`
	SortBy              string   `json:"sort_by,omitempty" jsonschema:"Sort column (ship: cargo_scu|min_buy_price; mission: reward_uec; blueprint: craft_time; item: min_buy_price|size)"`
	ItemType            string   `json:"item_type,omitempty" jsonschema:"Canonical item_type for kind=item (e.g. Shield, QuantumDrive, PowerPlant, Cooler, WeaponGun, WeaponPersonal, Armor, WeaponMining, MiningModifier, Gadget, SalvageHead, SalvageModifier, Missile, MissileLauncher, Radar, Turret, TractorBeam)"`
	Size                *int     `json:"size,omitempty" jsonschema:"Component size for kind=item (S0..S10)"`
	Grade               string   `json:"grade,omitempty" jsonschema:"Item grade A/B/C/D (kind=item)"`
	Class               string   `json:"class,omitempty" jsonschema:"Item class Military/Stealth/Industrial/Civilian/Competition (kind=item)"`
	Limit               int      `json:"limit,omitempty" jsonschema:"Max rows; default 10, max 30"`
}

type BestPricesIn struct {
	Commodity string  `json:"commodity,omitempty" jsonschema:"Commodity name (CN/EN/alias); optional when terminal is provided"`
	Terminal  string  `json:"terminal,omitempty" jsonschema:"Optional terminal/shop display name; lists that terminal's prices when commodity is omitted, or filters commodity prices at that terminal"`
	Side      string  `json:"side,omitempty" jsonschema:"buy or sell; default sell (terminal-only mode lists both when omitted)"`
	System    string  `json:"system,omitempty" jsonschema:"Optional star system filter (Stanton/Pyro/Nyx or 中文)"`
	Location  string  `json:"location,omitempty" jsonschema:"Optional planet/location subtree filter (Crusader / 十字军 rolls up all child terminals via ancestry_path)"`
	Limit     int     `json:"limit,omitempty" jsonschema:"Max rows; default 8"`
	CargoSCU  float64 `json:"cargo_scu,omitempty" jsonschema:"Optional cargo capacity in SCU; computes trade_profit in meta"`
	MaxBudget float64 `json:"max_budget,omitempty" jsonschema:"Optional capital budget in aUEC; caps affordable SCU in trade_profit"`
}

type QueryRelationsIn struct {
	Entity     string `json:"entity" jsonschema:"Entity name/alias/id"`
	EntityKind string `json:"entity_kind,omitempty" jsonschema:"Optional source entity kind (ship/commodity/terminal/location/faction/blueprint/blueprint_pool/item/mission)"`
	RelType    string `json:"rel_type,omitempty" jsonschema:"Optional relation type filter (e.g. blueprint_requires, crafts, mission_reward_blueprint_pool, pool_contains_blueprint, mission_faction, mission_location, mission_rep_reward, mission_spawns_ship, refinery_yield_bonus)"`
	Direction  string `json:"direction,omitempty" jsonschema:"outbound | inbound | both (default both)"`
	System     string `json:"system,omitempty" jsonschema:"Optional star system filter"`
	Location   string `json:"location,omitempty" jsonschema:"Optional location subtree filter (ancestry_path rollup)"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Max rows; default 15"`
}

type OperatorIn struct {
	Op             string   `json:"op" jsonschema:"Deterministic operator: compare | trade_plan | blueprint_chain"`
	Entities       []string `json:"entities,omitempty" jsonschema:"2-4 entities for compare, or ship/commodity hints for trade_plan"`
	Kind           string   `json:"kind,omitempty" jsonschema:"Optional entity kind for compare (ship/blueprint/commodity)"`
	Blueprint      string   `json:"blueprint,omitempty" jsonschema:"Blueprint or crafted item name for blueprint_chain"`
	CargoSCU       float64  `json:"cargo_scu,omitempty" jsonschema:"Cargo capacity in SCU for trade_plan"`
	MaxBudget      float64  `json:"max_budget,omitempty" jsonschema:"Capital budget in aUEC for trade_plan"`
	System         string   `json:"system,omitempty" jsonschema:"Star system filter for trade_plan"`
	SameSystemOnly bool     `json:"same_system_only,omitempty" jsonschema:"Restrict trade_plan to one system"`
	ExcludeIllegal *bool    `json:"exclude_illegal,omitempty" jsonschema:"Exclude illegal commodities in trade_plan (default true)"`
	RoundTrip      bool     `json:"round_trip,omitempty" jsonschema:"Plan round-trip routes in trade_plan"`
	Limit          int      `json:"limit,omitempty" jsonschema:"Max routes in trade_plan; default 5"`
}

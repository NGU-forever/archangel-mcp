package mcp

import (
	"fmt"
	"sort"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/frankxiong/sc-search/internal/mechanics"
)

// Single-source closed-set enums published in MCP tool InputSchemas and
// mirrored by backend validation so models cannot silently fabricate values.
var (
	enumEntityKinds = []string{
		"ship", "commodity", "terminal", "location",
		"faction", "blueprint", "blueprint_pool", "item", "mission",
	}
	enumFilterKinds = []string{
		"ship", "mission", "blueprint", "location", "item",
	}
	enumDetails = []string{"compact", "full"}
	enumSortBy  = []string{
		"cargo_scu", "min_buy_price", "reward_uec", "craft_time", "size",
	}
	// Canonical item_profiles.item_type values present in the live DB.
	// Legacy aliases (ShipWeapon / FPSWeapon / MiningLaser) remain accepted
	// at the query layer for compatibility, while MCP schemas advertise the
	// real values directly so models hit the full catalog on the first call.
	enumItemTypes = []string{
		"Armor", "WeaponPersonal", "WeaponGun",
		"PowerPlant", "Cooler", "Shield", "QuantumDrive",
		"MissileLauncher", "Missile", "Radar", "Turret",
		"WeaponMining", "MiningModifier", "Gadget",
		"SalvageHead", "SalvageModifier",
		"TractorBeam", "DockingCollar", "Container",
	}
	enumItemGrades  = []string{"A", "B", "C", "D"}
	enumItemClasses = []string{"Civilian", "Competition", "Industrial", "Military", "Stealth"}
	enumPriceSides  = []string{"buy", "sell"}
	// Canonical relations.rel_type values present in the live DB.
	enumRelationTypes = []string{
		"mission_location",
		"mission_spawns_ship",
		"blueprint_requires",
		"mission_spawns_cargo",
		"crafts",
		"mission_faction",
		"mission_rep_reward",
		"mission_cargo",
		"mission_reward_blueprint_pool",
		"pool_contains_blueprint",
		"mission_reward_item",
		"refinery_yield_bonus",
		"located_in",
	}
	enumDirections   = []string{"outbound", "inbound", "both"}
	enumOperatorOps  = []string{"compare", "trade_plan", "blueprint_chain"}
	enumCompareKinds = []string{"ship", "blueprint", "commodity"}

	enumRememberKinds   = []string{"alias", "tip", "source"}
	enumRememberDomains = []string{
		"mining", "trade", "loadout", "blueprint", "mission", "ship", "wiki", "general",
	}
)

func mechanicsTopicEnums() []string {
	cards := mechanics.ListAll()
	if len(cards) == 0 {
		return []string{
			"crafting_and_blueprints",
			"mining_and_crafting",
			"missions_and_reputation",
			"pyro_and_crime_survival",
			"salvage_and_medical",
			"ship_buying_and_progression",
			"ship_loadout",
			"trading_and_hauling",
		}
	}
	out := make([]string, 0, len(cards))
	for _, c := range cards {
		if c.Topic != "" {
			out = append(out, c.Topic)
		}
	}
	sort.Strings(out)
	return out
}

func toAnySlice(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

// inputSchemaWithEnums derives a JSON Schema from T and attaches native JSON
// Schema "enum" constraints to the specified property names.
func inputSchemaWithEnums[T any](enums map[string][]string) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("build tool input schema: %v", err))
	}
	for field, values := range enums {
		prop, ok := schema.Properties[field]
		if !ok {
			panic(fmt.Sprintf("schema enum references unknown property %q", field))
		}
		prop.Enum = toAnySlice(values)
	}
	return schema
}

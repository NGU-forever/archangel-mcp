package ingest

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// referencePools extracts the high-value SCMDB top-level keys that used to be
// dropped after JSON decode: resource/ship/cargo pools, reputation scopes and
// the region topology.
func (a *scmdbApply) referencePools(payload map[string]any) error {
	for uid, raw := range anyx.StringMap(payload["resourcePools"]) {
		meta := anyx.StringMap(raw)
		if meta == nil {
			continue
		}
		if name := strings.TrimSpace(anyx.String(meta["name"])); name != "" {
			a.resourceNames[uid] = name
		}
	}
	for uid, raw := range anyx.StringMap(payload["shipPools"]) {
		names := anyx.Strings(raw)
		if len(names) > 0 {
			a.shipPools[uid] = names
		}
	}
	for key, raw := range anyx.StringMap(payload["cargoManifestPools"]) {
		meta := anyx.StringMap(raw)
		if meta == nil {
			continue
		}
		var names []string
		for _, resRaw := range anyx.Slice(meta["resources"]) {
			res := anyx.StringMap(resRaw)
			if name := strings.TrimSpace(anyx.String(res["name"])); name != "" {
				names = append(names, name)
			}
		}
		a.cargoPools[key] = names
	}
	for guid, raw := range anyx.StringMap(payload["scopes"]) {
		scope := anyx.StringMap(raw)
		if scope == nil {
			continue
		}
		name := anyx.First(anyx.String(scope["displayName"]), guid)
		entityID, err := UpsertEntity(a.conn, "scope", name, a.version, "", "scmdb-scope-"+guid)
		if err != nil {
			return err
		}
		_ = UpsertAlias(a.conn, entityID, name, "en", scmdbSource)
		ranks, _ := json.Marshal(anyx.Slice(scope["ranks"]))
		_ = UpsertFact(a.conn, entityID, "ranks_json", scmdbSource, a.version, &a.runID, string(ranks), nil, "")
		a.scopeIDs[guid] = entityID
		a.count++
	}
	for systemKey, raw := range anyx.StringMap(payload["regions"]) {
		region := anyx.StringMap(raw)
		if region == nil {
			continue
		}
		system := anyx.First(anyx.String(region["name"]), systemKey)
		var starID int64
		for _, locRaw := range anyx.Slice(region["locations"]) {
			loc := anyx.StringMap(locRaw)
			if loc == nil {
				continue
			}
			name := strings.TrimSpace(anyx.String(loc["name"]))
			if name == "" || strings.HasPrefix(name, "@") {
				continue
			}
			nav := anyx.String(loc["navIcon"])
			locID, err := UpsertEntity(a.conn, "location", name, a.version, "", "scmdb-loc-"+strings.TrimSpace(anyx.String(loc["guid"])))
			if err != nil {
				return err
			}
			_ = UpsertAlias(a.conn, locID, name, "en", scmdbSource)
			_ = UpsertFact(a.conn, locID, "system", scmdbSource, a.version, &a.runID, system, nil, "")
			if nav != "" && nav != "Default" {
				_ = UpsertFact(a.conn, locID, "location_type", scmdbSource, a.version, &a.runID, nav, nil, "")
			}
			if nav == "Star" {
				starID = locID
			} else if starID != 0 && locID != starID {
				meta, _ := json.Marshal(map[string]any{"nav_icon": nav})
				_ = InsertRelation(a.conn, locID, starID, "located_in", scmdbSource, a.version, nil, string(meta))
			}
			a.count++
		}
	}
	// Reputation reward ladders: an array of pools referenced by
	// contracts[*].factionRewardsIndex.
	for _, poolRaw := range anyx.Slice(payload["factionRewardsPools"]) {
		pool := []map[string]any{}
		for _, entryRaw := range anyx.Slice(poolRaw) {
			if entry := anyx.StringMap(entryRaw); entry != nil {
				pool = append(pool, entry)
			}
		}
		a.repPools = append(a.repPools, pool)
	}
	// pyroRegions is keyed A..D rather than by system name; everything belongs to
	// the Pyro system and reuses the same location entities as regions.
	for regionKey, raw := range anyx.StringMap(payload["pyroRegions"]) {
		region := anyx.StringMap(raw)
		if region == nil {
			continue
		}
		var starID int64
		_ = a.conn.QueryRow("SELECT id FROM entities WHERE kind = 'location' AND canonical_name = 'Pyro' ORDER BY id LIMIT 1").Scan(&starID)
		for _, locRaw := range anyx.Slice(region["locations"]) {
			loc := anyx.StringMap(locRaw)
			if loc == nil {
				continue
			}
			name := strings.TrimSpace(anyx.String(loc["name"]))
			if name == "" || strings.HasPrefix(name, "@") {
				continue
			}
			nav := anyx.String(loc["navIcon"])
			locID, err := UpsertEntity(a.conn, "location", name, a.version, "", "scmdb-loc-"+strings.TrimSpace(anyx.String(loc["guid"])))
			if err != nil {
				return err
			}
			_ = UpsertAlias(a.conn, locID, name, "en", scmdbSource)
			_ = UpsertFact(a.conn, locID, "system", scmdbSource, a.version, &a.runID, "Pyro", nil, "")
			_ = UpsertFact(a.conn, locID, "pyro_region", scmdbSource, a.version, &a.runID, regionKey, nil, "")
			if nav != "" && nav != "Default" {
				_ = UpsertFact(a.conn, locID, "location_type", scmdbSource, a.version, &a.runID, nav, nil, "")
			}
			if nav == "Star" {
				starID = locID
			} else if starID != 0 && locID != starID {
				meta, _ := json.Marshal(map[string]any{"nav_icon": nav, "pyro_region": regionKey})
				_ = InsertRelation(a.conn, locID, starID, "located_in", scmdbSource, a.version, nil, string(meta))
			}
			a.count++
		}
	}
	return nil
}

// missionExtra ingests the contract fields the old parser ignored: story text,
// share/reaccept rules, hauling cargo, prerequisites and enemy ship pools.
func (a *scmdbApply) missionExtra(contract map[string]any, entityID int64) {
	if desc := strings.TrimSpace(anyx.String(contract["description"])); desc != "" {
		if len(desc) > 1500 {
			desc = desc[:1500]
		}
		a.factText(entityID, "description", desc)
	}
	for key, factKey := range map[string]string{
		"canBeShared":                "can_be_shared",
		"onceOnly":                   "once_only",
		"canReacceptAfterAbandoning": "can_reaccept_after_abandoning",
		"canReacceptAfterFailing":    "can_reaccept_after_failing",
		"availableInPrison":          "available_in_prison",
	} {
		if v := contract[key]; v != nil {
			a.factBool(entityID, factKey, v)
		}
	}
	if n := maybeFloat(contract["maxPlayersPerInstance"]); n != nil {
		_ = UpsertFact(a.conn, entityID, "max_players", scmdbSource, a.version, &a.runID, "", n, "")
	}

	// Hauling orders: decode the 12-hex resource id through resourcePools.
	var orders []map[string]any
	for _, raw := range anyx.Slice(contract["haulingOrders"]) {
		order := anyx.StringMap(raw)
		if order == nil {
			continue
		}
		uid := strings.TrimSpace(anyx.String(order["resource"]))
		name := a.resourceNames[uid]
		if name == "" {
			continue
		}
		minSCU := maybeFloat(order["minSCU"])
		maxSCU := maybeFloat(order["maxSCU"])
		orders = append(orders, map[string]any{
			"resource": uid, "name": name,
			"min_scu": minSCU, "max_scu": maxSCU,
			"max_container_size": maybeFloat(order["maxContainerSize"]),
		})
		matID, err := UpsertEntity(a.conn, "commodity", name, a.version, "", "scmdb-resource-"+uid)
		if err != nil {
			continue
		}
		_ = UpsertAlias(a.conn, matID, name, "en", scmdbSource)
		var qty *float64
		if maxSCU != nil {
			qty = maxSCU
		}
		meta, _ := json.Marshal(map[string]any{"resource": uid, "min_scu": minSCU})
		_ = InsertRelation(a.conn, entityID, matID, "mission_cargo", scmdbSource, a.version, qty, string(meta))
	}
	if len(orders) > 0 {
		raw, _ := json.Marshal(orders)
		a.factText(entityID, "hauling_orders_json", string(raw))
	}

	// Prerequisites: keep the structured payload so the answer can quote it.
	if pre := contract["prerequisites"]; pre != nil {
		if raw, err := json.Marshal(pre); err == nil {
			a.factText(entityID, "prerequisites_json", string(raw))
		}
	}

	a.missionRepRewards(contract, entityID)
	a.missionSpawns(contract, entityID)
}

// missionRepRewards decodes factionRewardsIndex through factionRewardsPools and
// links the mission to the reputation scope with the awarded points.
func (a *scmdbApply) missionRepRewards(contract map[string]any, entityID int64) {
	idx, ok := asIntID(contract["factionRewardsIndex"])
	if !ok || idx < 0 || idx >= len(a.repPools) {
		return
	}
	entries := a.repPools[idx]
	if len(entries) == 0 {
		return
	}
	total := 0.0
	for _, entry := range entries {
		amount := anyx.Float(entry["amount"])
		total += amount
		scopeGuid := anyx.String(entry["scopeGuid"])
		scopeID, hasScope := a.scopeIDs[scopeGuid]
		if !hasScope {
			continue
		}
		meta, _ := json.Marshal(map[string]any{
			"faction_guid": entry["factionGuid"],
			"scope_guid":   scopeGuid,
			"amount":       amount,
		})
		_ = InsertRelation(a.conn, entityID, scopeID, "mission_rep_reward", scmdbSource, a.version, &amount, string(meta))
	}
	if raw, err := json.Marshal(entries); err == nil {
		a.factText(entityID, "rep_reward_json", string(raw))
	}
	if total > 0 {
		_ = UpsertFact(a.conn, entityID, "rep_reward_total", scmdbSource, a.version, &a.runID, "", &total, "rep")
	}
}

func (a *scmdbApply) missionSpawns(contract map[string]any, entityID int64) {
	enc := anyx.StringMap(contract["shipEncounters"])
	if enc == nil {
		return
	}
	spawn := anyx.StringMap(enc["spawnConfig"])
	if spawn == nil {
		return
	}
	seen := map[string]bool{}
	manifests := map[string]bool{}
	addCargo := func(value any, role string) {
		keys := anyx.Strings(value)
		if len(keys) == 0 {
			if s := anyx.String(value); s != "" {
				keys = []string{s}
			}
		}
		for _, key := range keys {
			if key == "" {
				continue
			}
			manifests[key] = true
			for _, name := range a.cargoPools[key] {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				cargoID, err := UpsertEntity(a.conn, "commodity", name, a.version, "", "scmdb-cargo-"+NormalizeCanonicalKey("commodity", name))
				if err != nil {
					continue
				}
				_ = UpsertAlias(a.conn, cargoID, name, "en", scmdbSource)
				meta, _ := json.Marshal(map[string]any{"manifest": key, "role": role})
				_ = InsertRelation(a.conn, entityID, cargoID, "mission_spawns_cargo", scmdbSource, a.version, nil, string(meta))
			}
		}
	}
	addPool := func(poolID, role string) {
		for _, name := range a.shipPools[poolID] {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			shipID, err := UpsertEntity(a.conn, "ship", name, a.version, "", "scmdb-ship-"+NormalizeCanonicalKey("ship", name))
			if err != nil {
				continue
			}
			_ = UpsertAlias(a.conn, shipID, name, "en", scmdbSource)
			meta, _ := json.Marshal(map[string]any{"role": role, "pool_id": poolID})
			_ = InsertRelation(a.conn, entityID, shipID, "mission_spawns_ship", scmdbSource, a.version, nil, string(meta))
		}
	}
	for _, groupRaw := range anyx.Slice(spawn["groups"]) {
		group := anyx.StringMap(groupRaw)
		if group == nil {
			continue
		}
		role := anyx.First(anyx.String(group["role"]), "Target")
		addPool(anyx.String(group["poolId"]), role)
		for _, waveRaw := range anyx.Slice(group["waves"]) {
			wave := anyx.StringMap(waveRaw)
			if wave == nil {
				continue
			}
			waveRole := anyx.First(anyx.String(wave["name"]), role)
			for _, slotRaw := range anyx.Slice(wave["slots"]) {
				slot := anyx.StringMap(slotRaw)
				if slot != nil {
					addPool(anyx.String(slot["poolId"]), waveRole)
					addCargo(slot["cargoManifest"], waveRole)
				}
			}
		}
	}
	if len(manifests) > 0 {
		list := make([]string, 0, len(manifests))
		for key := range manifests {
			list = append(list, key)
		}
		sort.Strings(list)
		if raw, err := json.Marshal(list); err == nil {
			a.factText(entityID, "cargo_manifests_json", string(raw))
		}
	}
}

func (a *scmdbApply) factBool(entityID int64, key string, value any) {
	flag := 0
	switch v := value.(type) {
	case bool:
		if v {
			flag = 1
		}
	case float64:
		if v != 0 {
			flag = 1
		}
	case string:
		if v == "1" || strings.EqualFold(v, "true") {
			flag = 1
		}
	}
	a.factText(entityID, key, map[int]string{0: "0", 1: "1"}[flag])
}

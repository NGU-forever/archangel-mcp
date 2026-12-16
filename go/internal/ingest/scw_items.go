package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

const (
	scwItemsSource      = "scw_items"
	scwItemsGameVersion = "scw-items-live"
)

// scwItemTypes lists the 21 core combat, ship-component, industrial, and FPS
// equipment categories synced from api.star-citizen.wiki/api/items. Clothing,
// food, and prop clutter are intentionally excluded to preserve retrieval signal.
var scwItemTypes = []string{
	"Shield", "QuantumDrive", "PowerPlant", "Cooler", "Radar",
	"WeaponGun", "Missile", "MissileLauncher", "Turret",
	"WeaponMining", "MiningModifier", "Gadget",
	"SalvageHead", "SalvageModifier",
	"WeaponPersonal",
	"Char_Armor_Helmet", "Char_Armor_Torso", "Char_Armor_Arms",
	"Char_Armor_Legs", "Char_Armor_Backpack", "Char_Armor_Undersuit",
}

func normalizeScwItemType(rawType, rawSubType string) (string, string) {
	t := strings.TrimSpace(rawType)
	sub := strings.TrimSpace(rawSubType)
	if strings.HasPrefix(t, "Char_Armor_") {
		slot := strings.TrimPrefix(t, "Char_Armor_")
		if slot != "" {
			return "Armor", slot
		}
		return "Armor", sub
	}
	return t, sub
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes])
}

func pickMapKeys(src map[string]any, keys ...string) map[string]any {
	if src == nil {
		return nil
	}
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := src[k]; ok && v != nil {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractScwItemStats(item map[string]any, rawType string) string {
	stats := map[string]any{}
	switch rawType {
	case "Shield":
		if m := pickMapKeys(anyx.StringMap(item["shield"]), "max_health", "regen_rate", "regen_time", "regen_delay"); m != nil {
			stats = m
		}
	case "QuantumDrive":
		if m := pickMapKeys(anyx.StringMap(item["quantum_drive"]), "quantum_speed", "spool_time", "cooldown_time", "fuel_rate", "standard_jump"); m != nil {
			stats = m
		}
	case "PowerPlant":
		if m := pickMapKeys(anyx.StringMap(item["power_plant"]), "power_output", "power_draw"); m != nil {
			stats = m
		}
	case "Cooler":
		if m := pickMapKeys(anyx.StringMap(item["cooler"]), "cooling_rate", "suppression_ir_factor", "suppression_heat_factor"); m != nil {
			stats = m
		}
	case "WeaponGun", "SalvageHead":
		if m := pickMapKeys(anyx.StringMap(item["vehicle_weapon"]), "class", "damage", "dps", "rpm", "range", "capacity"); m != nil {
			stats = m
		}
	case "WeaponPersonal":
		if m := pickMapKeys(anyx.StringMap(item["personal_weapon"]), "class", "rpm", "effective_range", "damage", "dps", "capacity"); m != nil {
			stats = m
		}
	case "Missile":
		if m := pickMapKeys(anyx.StringMap(item["missile"]), "signal_type", "lock_time", "tracking_signal_min", "speed", "damage_total", "damages"); m != nil {
			stats = m
		}
	case "MissileLauncher":
		if m := pickMapKeys(item, "max_missiles", "min_size", "max_size"); m != nil {
			stats = m
		}
	case "Turret":
		if m := pickMapKeys(item, "max_mounts", "min_size", "max_size"); m != nil {
			stats = m
		}
	case "WeaponMining":
		if m := pickMapKeys(anyx.StringMap(item["mining_laser"]), "power_transfer", "optimal_range", "maximum_range", "extraction_throughput", "module_slots"); m != nil {
			stats = m
		}
	case "MiningModifier", "Gadget":
		if m := anyx.StringMap(item["mining_modifier"]); m != nil {
			stats["modifier"] = m
		}
		if m := anyx.StringMap(item["mining_module"]); m != nil {
			stats["module"] = m
		}
	case "SalvageModifier":
		if m := anyx.StringMap(item["weapon_modifier"]); m != nil {
			stats = m
		}
	case "Radar":
		if m := anyx.StringMap(item["radar"]); m != nil {
			stats = m
		}
	default:
		if strings.HasPrefix(rawType, "Char_Armor_") {
			if m := pickMapKeys(anyx.StringMap(item["suit_armor"]), "damage_reduction", "armor_type"); m != nil {
				stats["armor"] = m
			}
			if m := pickMapKeys(anyx.StringMap(item["temperature_resistance"]), "min", "max"); m != nil {
				stats["temp_c"] = m
			}
			if m := pickMapKeys(anyx.StringMap(item["inventory"]), "scu", "micro_scu"); m != nil {
				stats["inventory"] = m
			}
		}
	}
	if len(stats) == 0 {
		return ""
	}
	raw, err := json.Marshal(stats)
	if err != nil || len(raw) > 1200 {
		return ""
	}
	return string(raw)
}

func upsertScwItemFacts(conn DBTX, entityID int64, item map[string]any, rawType, itemType, subType, gv string, run *int64) {
	if itemType != "" {
		_ = UpsertFact(conn, entityID, "item_type", scwItemsSource, gv, run, itemType, nil, "")
	}
	if subType != "" {
		_ = UpsertFact(conn, entityID, "sub_type", scwItemsSource, gv, run, subType, nil, "")
	}
	if mfr := anyx.StringMap(item["manufacturer"]); mfr != nil {
		if mn := anyx.String(mfr["name"]); mn != "" {
			_ = UpsertFact(conn, entityID, "manufacturer", scwItemsSource, gv, run, mn, nil, "")
		}
		if code := anyx.String(mfr["code"]); code != "" {
			_ = UpsertFact(conn, entityID, "manufacturer_code", scwItemsSource, gv, run, code, nil, "")
		}
	}
	if sz := maybeFloat(item["size"]); sz != nil {
		_ = UpsertFact(conn, entityID, "size", scwItemsSource, gv, run, "", sz, "")
	}
	if grade := strings.TrimSpace(anyx.String(item["grade"])); grade != "" {
		_ = UpsertFact(conn, entityID, "grade", scwItemsSource, gv, run, grade, nil, "")
	}
	if cls := strings.TrimSpace(anyx.String(item["class"])); cls != "" {
		_ = UpsertFact(conn, entityID, "class", scwItemsSource, gv, run, cls, nil, "")
	}
	if mass := maybeFloat(item["mass"]); mass != nil && *mass > 0 {
		_ = UpsertFact(conn, entityID, "mass", scwItemsSource, gv, run, "", mass, "kg")
	}
	if b, ok := item["is_craftable"].(bool); ok && b {
		_ = UpsertFact(conn, entityID, "is_craftable", scwItemsSource, gv, run, "true", nil, "")
	}
	if b, ok := item["is_lootable"].(bool); ok && b {
		_ = UpsertFact(conn, entityID, "is_lootable", scwItemsSource, gv, run, "true", nil, "")
	}
	if statsJSON := extractScwItemStats(item, rawType); statsJSON != "" {
		_ = UpsertFact(conn, entityID, "key_stats_json", scwItemsSource, gv, run, statsJSON, nil, "")
	}
	if descZH := truncateRunes(localized(item["description"], "zh_CN"), 800); descZH != "" {
		_ = UpsertFact(conn, entityID, "description_zh", scwItemsSource, gv, run, descZH, nil, "")
	}
	if webURL := strings.TrimSpace(anyx.String(item["web_url"])); webURL != "" {
		_ = UpsertFact(conn, entityID, "web_url", scwItemsSource, gv, run, webURL, nil, "")
	}
}

// ApplyScwItems writes api.star-citizen.wiki /api/items rows into entities,
// aliases, and facts under source "scw_items".
func ApplyScwItems(conn DBTX, items []map[string]any, runID int64, gameVersion string) (int, string, error) {
	gv := strings.TrimSpace(gameVersion)
	for _, it := range items {
		if gv != "" {
			break
		}
		if v := strings.TrimSpace(anyx.String(it["version"])); v != "" {
			gv = v
		}
	}
	if gv == "" {
		gv = scwItemsGameVersion
	}
	if err := ClearStagedSource(conn, scwItemsSource); err != nil {
		return 0, gv, err
	}
	if _, err := conn.Exec(`DELETE FROM facts WHERE source = ?`, scwItemsSource); err != nil {
		return 0, gv, err
	}
	if _, err := conn.Exec(`DELETE FROM aliases WHERE source = ?`, scwItemsSource); err != nil {
		return 0, gv, err
	}
	run := runID
	seen := map[string]struct{}{}
	count := 0
	for _, item := range items {
		uid := strings.TrimSpace(anyx.String(item["uuid"]))
		name := strings.TrimSpace(anyx.String(item["name"]))
		if uid == "" || name == "" {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		slug := strings.TrimSpace(anyx.String(item["slug"]))
		entityID, err := UpsertEntity(conn, "item", name, gv, slug, "scw-item-"+uid)
		if err != nil {
			return count, gv, err
		}
		_ = UpsertAlias(conn, entityID, name, "en", scwItemsSource)
		if slug != "" && !strings.EqualFold(slug, name) {
			_ = UpsertAlias(conn, entityID, slug, "en", scwItemsSource)
		}
		rawType := strings.TrimSpace(anyx.String(item["type"]))
		rawSub := strings.TrimSpace(anyx.String(item["sub_type"]))
		itemType, subType := normalizeScwItemType(rawType, rawSub)
		upsertScwItemFacts(conn, entityID, item, rawType, itemType, subType, gv, &run)
		count++
	}
	return count, gv, nil
}

func scwGetJSONRetry(client *http.Client, rawURL string) (map[string]any, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", scwUserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 400 * time.Millisecond)
			continue
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			time.Sleep(time.Duration(attempt+1) * 400 * time.Millisecond)
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("SCW HTTP %d", resp.StatusCode)
			time.Sleep(time.Duration(attempt+1) * 600 * time.Millisecond)
			continue
		}
		if resp.StatusCode >= 400 {
			snip := string(body)
			if len(snip) > 200 {
				snip = snip[:200]
			}
			return nil, fmt.Errorf("SCW HTTP %d: %s", resp.StatusCode, snip)
		}
		var env map[string]any
		if err := json.Unmarshal(body, &env); err != nil {
			return nil, err
		}
		return env, nil
	}
	return nil, lastErr
}

func scwFetchItemTypes(client *http.Client, types []string) ([]map[string]any, error) {
	if client == nil {
		client = &http.Client{Timeout: 45 * time.Second}
	}
	var out []map[string]any
	for _, t := range types {
		page := 1
		for {
			q := url.Values{}
			q.Set("page[size]", "200")
			q.Set("page[number]", strconv.Itoa(page))
			q.Set("filter[type]", t)
			env, err := scwGetJSONRetry(client, scwBase+"/api/items?"+q.Encode())
			if err != nil {
				return nil, fmt.Errorf("fetch item type %s page %d: %w", t, page, err)
			}
			chunk := anyx.Slice(env["data"])
			for _, raw := range chunk {
				if m := anyx.StringMap(raw); m != nil {
					out = append(out, m)
				}
			}
			last := page
			if meta := anyx.StringMap(env["meta"]); meta != nil {
				if n := maybeFloat(meta["last_page"]); n != nil {
					last = int(*n)
				}
			}
			if page >= last || len(chunk) == 0 {
				break
			}
			page++
			time.Sleep(60 * time.Millisecond)
		}
		time.Sleep(80 * time.Millisecond)
	}
	return out, nil
}

// SyncScwItems applies offline item rows or fetches the 21 core equipment types
// from api.star-citizen.wiki/api/items.
func SyncScwItems(conn *sql.DB, items []map[string]any) (int, error) {
	runID, err := StartRun(conn, scwItemsSource, "")
	if err != nil {
		return 0, err
	}
	if items == nil {
		var fetchErr error
		items, fetchErr = scwFetchItemTypes(nil, scwItemTypes)
		if fetchErr != nil {
			_ = FinishRun(conn, runID, "failed", nil, fetchErr.Error(), "")
			return 0, fetchErr
		}
	}
	var gv string
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		n, ver, applyErr := ApplyScwItems(tx, items, runID, "")
		gv = ver
		return n, applyErr
	})
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	rc := count
	if err := FinishRun(conn, runID, "ok", &rc, "", gv); err != nil {
		return count, err
	}
	return count, nil
}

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
	scwBase           = "https://api.star-citizen.wiki"
	scwUserAgent      = "SC_Search-ingest/0.1"
	scwAPISource      = "scw_api"
	scwAPIGameVersion = "scw-live"
	scwBPSource       = "scw_blueprint"
	scwBPGameVersion  = "scw-blueprint-live"
)

func localized(value any, lang string) string {
	if value == nil {
		return ""
	}
	if m, ok := value.(map[string]any); ok {
		if v := anyx.String(m[lang]); v != "" {
			return v
		}
		if v := anyx.String(m["en_EN"]); v != "" {
			return v
		}
		for _, v := range m {
			if s := anyx.String(v); s != "" {
				return s
			}
		}
		return ""
	}
	return fmt.Sprint(value)
}

// ApplyScwVehicles mirrors Python apply_scw_vehicles.
//
// Category labels (size/type/production_status/career/foci) are facts, never aliases:
// a Chinese label such as「可飞行」or「小」is a property value shared by hundreds of
// ships and would make ResolveName return the whole fleet. Only the entity's own
// name / game_name / slug become aliases.
func ApplyScwVehicles(conn DBTX, vehicles []map[string]any, runID int64, gameVersion string) (int, error) {
	if gameVersion == "" {
		gameVersion = scwAPIGameVersion
	}
	if err := ClearStagedSource(conn, scwAPISource); err != nil {
		return 0, err
	}
	if err := ClearSourceFactsRelations(conn, scwAPISource, gameVersion); err != nil {
		return 0, err
	}
	// Rebuild this source's aliases from scratch so stale polluted rows written by
	// older versions disappear on the next sync (no separate migration script).
	if _, err := conn.Exec(`DELETE FROM aliases WHERE source = ?`, scwAPISource); err != nil {
		return 0, err
	}
	run := runID
	count := 0
	for _, v := range vehicles {
		name := anyx.First(anyx.String(v["name"]), anyx.String(v["game_name"]), anyx.String(v["slug"]))
		uuid := anyx.String(v["uuid"])
		if name == "" || uuid == "" {
			continue
		}
		canonical := anyx.First(anyx.String(v["game_name"]), name)
		entityID, err := UpsertEntity(conn, "ship", canonical, gameVersion, anyx.String(v["slug"]), "scw-ship-"+uuid)
		if err != nil {
			return count, err
		}
		// Only the entity's own name / game_name / slug are aliases.
		_ = UpsertAlias(conn, entityID, name, "en", scwAPISource)
		if canonical != name {
			_ = UpsertAlias(conn, entityID, canonical, "en", scwAPISource)
		}
		if slug := anyx.String(v["slug"]); slug != "" {
			_ = UpsertAlias(conn, entityID, slug, "en", scwAPISource)
		}
		if mfr := anyx.StringMap(v["manufacturer"]); mfr != nil {
			if mn := anyx.String(mfr["name"]); mn != "" {
				_ = UpsertFact(conn, entityID, "manufacturer", scwAPISource, gameVersion, &run, mn, nil, "")
			}
			if code := anyx.String(mfr["code"]); code != "" {
				_ = UpsertFact(conn, entityID, "manufacturer_code", scwAPISource, gameVersion, &run, code, nil, "")
			}
		}
		if cargo := maybeFloat(v["cargo_capacity"]); cargo != nil {
			_ = UpsertFact(conn, entityID, "cargo_scu", scwAPISource, gameVersion, &run, "", cargo, "SCU")
		}
		for _, pair := range [][2]string{{"size", "size"}, {"type", "type"}, {"production_status", "production_status"}, {"career", "career"}} {
			en := localized(v[pair[0]], "en_EN")
			zh := localized(v[pair[0]], "zh_CN")
			if en != "" {
				_ = UpsertFact(conn, entityID, pair[1], scwAPISource, gameVersion, &run, en, nil, "")
			}
			// Chinese category labels are facts, not aliases (they are shared by many ships).
			if zh != "" {
				_ = UpsertFact(conn, entityID, pair[1]+"_zh", scwAPISource, gameVersion, &run, zh, nil, "")
			}
		}
		foci := anyx.Slice(v["foci"])
		if len(foci) > 0 {
			var labelsEN, labelsZH []string
			for _, focus := range foci {
				en := localized(focus, "en_EN")
				zh := localized(focus, "zh_CN")
				if en != "" {
					labelsEN = append(labelsEN, en)
				}
				if zh != "" {
					labelsZH = append(labelsZH, zh)
				}
			}
			if len(labelsEN) > 0 {
				_ = UpsertFact(conn, entityID, "foci", scwAPISource, gameVersion, &run, strings.Join(labelsEN, ", "), nil, "")
			}
			if len(labelsZH) > 0 {
				_ = UpsertFact(conn, entityID, "foci_zh", scwAPISource, gameVersion, &run, strings.Join(labelsZH, ", "), nil, "")
			}
		}
		descSrc := v["description"]
		if descSrc == nil {
			descSrc = v["game_description"]
		}
		if descEN := localized(descSrc, "en_EN"); descEN != "" {
			if len(descEN) > 2000 {
				descEN = descEN[:2000]
			}
			_ = UpsertFact(conn, entityID, "description", scwAPISource, gameVersion, &run, descEN, nil, "")
		}
		if descZH := localized(descSrc, "zh_CN"); descZH != "" {
			if len(descZH) > 2000 {
				descZH = descZH[:2000]
			}
			_ = UpsertFact(conn, entityID, "description_zh", scwAPISource, gameVersion, &run, descZH, nil, "")
		}
		for _, massKey := range []string{"mass", "mass_total"} {
			if n := maybeFloat(v[massKey]); n != nil {
				_ = UpsertFact(conn, entityID, massKey, scwAPISource, gameVersion, &run, "", n, "kg")
			}
		}
		if hp := summarizeVehiclePorts(v["ports"]); hp != "" {
			_ = UpsertFact(conn, entityID, "hardpoints_json", scwAPISource, gameVersion, &run, hp, nil, "")
		}
		count++
	}
	return count, nil
}

func findBlueprintID(conn DBTX, apiUUID, outputName string) (int64, bool) {
	var id int64
	for _, uuid := range []string{"scmdb-bp-" + apiUUID, "scw-bp-" + apiUUID} {
		err := conn.QueryRow(`
			SELECT id FROM entities
			WHERE kind = 'blueprint' AND uuid = ? COLLATE NOCASE
			LIMIT 1
		`, uuid).Scan(&id)
		if err == nil {
			return id, true
		}
	}
	err := conn.QueryRow(`
		SELECT id FROM entities
		WHERE kind = 'blueprint' AND canonical_name = ? COLLATE NOCASE
		ORDER BY id LIMIT 1
	`, outputName).Scan(&id)
	return id, err == nil
}

// ApplyScwBlueprints mirrors Python apply_scw_blueprints.
func ApplyScwBlueprints(conn DBTX, blueprints []map[string]any, runID int64) (int, error) {
	if err := ClearStagedSource(conn, scwBPSource); err != nil {
		return 0, err
	}
	if _, err := conn.Exec(`DELETE FROM facts WHERE source = ?`, scwBPSource); err != nil {
		return 0, err
	}
	if _, err := conn.Exec(`DELETE FROM relations WHERE source = ?`, scwBPSource); err != nil {
		return 0, err
	}
	run := runID
	count := 0
	for _, bp := range blueprints {
		apiUUID := strings.TrimSpace(anyx.String(bp["uuid"]))
		outputName := strings.TrimSpace(anyx.String(bp["output_name"]))
		if apiUUID == "" || outputName == "" {
			continue
		}
		entityID, ok := findBlueprintID(conn, apiUUID, outputName)
		if !ok {
			var err error
			entityID, err = UpsertEntity(conn, "blueprint", outputName, scwBPGameVersion, "", "scw-bp-"+apiUUID)
			if err != nil {
				return count, err
			}
			_ = UpsertAlias(conn, entityID, outputName, "en", scwBPSource)
		}
		if n := maybeFloat(bp["craft_time_seconds"]); n != nil {
			_ = UpsertFact(conn, entityID, "craft_time_seconds", scwBPSource, scwBPGameVersion, &run, "", n, "s")
		}
		if label := anyx.String(bp["craft_time_label"]); label != "" {
			_ = UpsertFact(conn, entityID, "craft_time_label", scwBPSource, scwBPGameVersion, &run, label, nil, "")
		}
		for _, ingRaw := range anyx.Slice(bp["ingredients"]) {
			ing := anyx.StringMap(ingRaw)
			if ing == nil {
				continue
			}
			matName := strings.TrimSpace(anyx.String(ing["name"]))
			if matName == "" {
				continue
			}
			kind := strings.ToLower(anyx.First(anyx.String(ing["kind"]), "resource"))
			entityKind := "item"
			if kind == "resource" {
				entityKind = "commodity"
			}
			matUUID := anyx.First(anyx.String(ing["resource_type_uuid"]), anyx.String(ing["item_uuid"]))
			uuid := ""
			if matUUID != "" {
				uuid = "scw-mat-" + matUUID
			}
			matID, err := UpsertEntity(conn, entityKind, matName, scwBPGameVersion, "", uuid)
			if err != nil {
				return count, err
			}
			_ = UpsertAlias(conn, matID, matName, "en", scwBPSource)
			var qty *float64
			unit := "count"
			if q := maybeFloat(ing["quantity_scu"]); q != nil {
				qty = q
				unit = "SCU"
			} else if q := maybeFloat(ing["quantity"]); q != nil {
				qty = q
			}
			meta, _ := json.Marshal(map[string]any{"unit": unit, "ingredient_kind": kind})
			_ = InsertRelation(conn, entityID, matID, "blueprint_requires", scwBPSource, scwBPGameVersion, qty, string(meta))
		}
		count++
	}
	return count, nil
}

func scwPaginate(client *http.Client, path string, pageSize int, delay time.Duration) ([]map[string]any, error) {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	page := 1
	var out []map[string]any
	for {
		q := url.Values{}
		q.Set("page[size]", strconv.Itoa(pageSize))
		q.Set("page[number]", strconv.Itoa(page))
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		req, err := http.NewRequest(http.MethodGet, scwBase+path+sep+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", scwUserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 400 {
			snip := string(body)
			if len(snip) > 200 {
				snip = snip[:200]
			}
			return nil, fmt.Errorf("SCW HTTP %d: %s", resp.StatusCode, snip)
		}
		var envelope map[string]any
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, err
		}
		chunk := anyx.Slice(envelope["data"])
		for _, item := range chunk {
			if m := anyx.StringMap(item); m != nil {
				out = append(out, m)
			}
		}
		meta := anyx.StringMap(envelope["meta"])
		last := page
		if meta != nil {
			if n := maybeFloat(meta["last_page"]); n != nil {
				last = int(*n)
			}
		}
		if page >= last || len(chunk) == 0 {
			break
		}
		page++
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return out, nil
}

// SyncScwVehicles applies offline vehicle list or fetches /api/vehicles.
func SyncScwVehicles(conn *sql.DB, vehicles []map[string]any) (int, error) {
	runID, err := StartRun(conn, scwAPISource, "")
	if err != nil {
		return 0, err
	}
	var fetchErr error
	if vehicles == nil {
		vehicles, fetchErr = scwPaginate(nil, "/api/vehicles?include=ports", 50, 50*time.Millisecond)
		if fetchErr != nil {
			_ = FinishRun(conn, runID, "failed", nil, fetchErr.Error(), "")
			return 0, fetchErr
		}
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		return ApplyScwVehicles(tx, vehicles, runID, scwAPIGameVersion)
	})
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	rc := count
	if err := FinishRun(conn, runID, "ok", &rc, "", scwAPIGameVersion); err != nil {
		return count, err
	}
	return count, nil
}

// SyncScwBlueprints applies offline blueprint rows or fetches /api/blueprints.
func SyncScwBlueprints(conn *sql.DB, rows []map[string]any) (int, error) {
	runID, err := StartRun(conn, scwBPSource, scwBPGameVersion)
	if err != nil {
		return 0, err
	}
	var fetchErr error
	if rows == nil {
		rows, fetchErr = scwPaginate(nil, "/api/blueprints", 50, 50*time.Millisecond)
		if fetchErr != nil {
			_ = FinishRun(conn, runID, "failed", nil, fetchErr.Error(), "")
			return 0, fetchErr
		}
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		return ApplyScwBlueprints(tx, rows, runID)
	})
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	rc := count
	if err := FinishRun(conn, runID, "ok", &rc, "", scwBPGameVersion); err != nil {
		return count, err
	}
	return count, nil
}

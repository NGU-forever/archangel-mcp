package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

func formatCraftTimeLabel(seconds float64) string {
	total := int(seconds + 0.5)
	if total <= 0 {
		return ""
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 && h == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%ds", total)
	}
	return strings.Join(parts, " ")
}

type sccraftAggMaterial struct {
	EntityKind string
	Name       string
	GUID       string
	LocKey     string
	Unit       string
	IngKind    string
	TotalQty   float64
	HasQty     bool
	MinQuality float64
	Slots      []map[string]any
}

func sccraftMaterialKind(unit, locKey string) (entityKind, normUnit, ingKind string) {
	lu := strings.ToLower(strings.TrimSpace(unit))
	lk := strings.ToLower(strings.TrimSpace(locKey))
	if lu == "scu" || strings.Contains(lk, "commodit") || strings.Contains(lk, "mineable") {
		if lu == "scu" || lu == "" {
			return "commodity", "SCU", "resource"
		}
		return "commodity", unit, "resource"
	}
	if lu == "" || lu == "count" || lu == "each" {
		return "item", "count", "item"
	}
	return "item", unit, "item"
}

func simplifyQualityEffects(raw any) []map[string]any {
	arr := anyx.Slice(raw)
	if len(arr) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m := anyx.StringMap(item)
		if m == nil {
			continue
		}
		stat := strings.TrimSpace(anyx.String(m["stat"]))
		if stat == "" {
			continue
		}
		entry := map[string]any{"stat": stat}
		for _, k := range []string{"quality_min", "quality_max", "modifier_at_min", "modifier_at_max"} {
			if v := maybeFloat(m[k]); v != nil {
				entry[k] = *v
			}
		}
		if t := strings.TrimSpace(anyx.String(m["type"])); t != "" {
			entry["type"] = t
		}
		out = append(out, entry)
	}
	return out
}

func extractSccraftSlotOption(ing map[string]any) (name, guid, locKey, unit string, qty, minQual *float64, alts []string) {
	opts := anyx.Slice(ing["options"])
	if len(opts) > 0 {
		if primary := anyx.StringMap(opts[0]); primary != nil {
			name = strings.TrimSpace(anyx.String(primary["name"]))
			guid = strings.TrimSpace(anyx.String(primary["guid"]))
			locKey = strings.TrimSpace(anyx.String(primary["loc_key"]))
			unit = strings.TrimSpace(anyx.String(primary["unit"]))
			qty = maybeFloat(primary["quantity_scu"])
			if qty == nil {
				qty = maybeFloat(primary["quantity"])
			}
			minQual = maybeFloat(primary["min_quality"])
		}
		for _, altRaw := range opts[1:] {
			if am := anyx.StringMap(altRaw); am != nil {
				if an := strings.TrimSpace(anyx.String(am["name"])); an != "" {
					alts = append(alts, an)
				}
			}
		}
	}
	if name == "" {
		name = strings.TrimSpace(anyx.String(ing["name"]))
	}
	if qty == nil {
		qty = maybeFloat(ing["quantity_scu"])
	}
	if qty == nil {
		qty = maybeFloat(ing["quantity"])
	}
	return
}

func aggregateSccraftIngredients(bp map[string]any) []*sccraftAggMaterial {
	order := []string{}
	byKey := map[string]*sccraftAggMaterial{}

	for _, ingRaw := range anyx.Slice(bp["ingredients"]) {
		ing := anyx.StringMap(ingRaw)
		if ing == nil {
			continue
		}
		matName, matGUID, matLocKey, matUnit, qty, minQual, alternatives := extractSccraftSlotOption(ing)
		if matName == "" {
			continue
		}
		entityKind, normUnit, ingKind := sccraftMaterialKind(matUnit, matLocKey)
		aggKey := entityKind + "|" + NormalizeCanonicalKey(entityKind, matName)
		agg, ok := byKey[aggKey]
		if !ok {
			agg = &sccraftAggMaterial{
				EntityKind: entityKind, Name: matName, GUID: matGUID,
				LocKey: matLocKey, Unit: normUnit, IngKind: ingKind,
			}
			byKey[aggKey] = agg
			order = append(order, aggKey)
		}
		if agg.GUID == "" && matGUID != "" {
			agg.GUID = matGUID
		}
		if agg.LocKey == "" && matLocKey != "" {
			agg.LocKey = matLocKey
		}
		if qty != nil {
			agg.TotalQty += *qty
			agg.HasQty = true
		}
		if minQual != nil && *minQual > agg.MinQuality {
			agg.MinQuality = *minQual
		}
		slotEntry := map[string]any{}
		if slotName := strings.TrimSpace(anyx.String(ing["slot"])); slotName != "" {
			slotEntry["slot"] = slotName
		}
		if qty != nil {
			slotEntry["qty"] = *qty
		}
		if minQual != nil && *minQual > 0 {
			slotEntry["min_quality"] = *minQual
		}
		if qEffects := simplifyQualityEffects(ing["quality_effects"]); len(qEffects) > 0 {
			slotEntry["quality_effects"] = qEffects
		}
		if len(alternatives) > 0 {
			slotEntry["alternatives"] = alternatives
		}
		if len(slotEntry) > 0 {
			agg.Slots = append(agg.Slots, slotEntry)
		}
	}

	sort.Strings(order)
	out := make([]*sccraftAggMaterial, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	return out
}

func simplifySccraftMissions(raw any) []map[string]any {
	arr := anyx.Slice(raw)
	if len(arr) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m := anyx.StringMap(item)
		if m == nil {
			continue
		}
		name := strings.TrimSpace(anyx.String(m["name"]))
		if name == "" {
			continue
		}
		mid := anyx.String(m["mission_id"])
		dedupKey := mid + "|" + strings.ToLower(name)
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}
		entry := map[string]any{"name": name}
		if mid != "" {
			entry["mission_id"] = mid
		}
		if dc := maybeFloat(m["drop_chance"]); dc != nil {
			entry["drop_chance"] = *dc
		}
		out = append(out, entry)
	}
	return out
}

func applySccraftBlueprintFacts(conn DBTX, bpID int64, bp map[string]any, bpSlug, gv string, run *int64) {
	if bpSlug != "" {
		_ = UpsertFact(conn, bpID, "blueprint_record", sccraftSource, gv, run, bpSlug, nil, "")
	}
	if ct := maybeFloat(bp["craft_time_seconds"]); ct != nil {
		_ = UpsertFact(conn, bpID, "craft_time_seconds", sccraftSource, gv, run, "", ct, "s")
		if label := formatCraftTimeLabel(*ct); label != "" {
			_ = UpsertFact(conn, bpID, "craft_time_label", sccraftSource, gv, run, label, nil, "")
		}
	}
	if cat := strings.TrimSpace(anyx.String(bp["category"])); cat != "" {
		_ = UpsertFact(conn, bpID, "category", sccraftSource, gv, run, cat, nil, "")
	}
	if lk := strings.TrimSpace(anyx.String(bp["loc_key"])); lk != "" {
		_ = UpsertFact(conn, bpID, "loc_key", sccraftSource, gv, run, lk, nil, "")
	}
	if tiers := maybeFloat(bp["tiers"]); tiers != nil {
		_ = UpsertFact(conn, bpID, "tiers", sccraftSource, gv, run, "", tiers, "")
	}
	if defOwned := maybeFloat(bp["default_owned"]); defOwned != nil {
		val := "0"
		if *defOwned != 0 {
			val = "1"
		}
		_ = UpsertFact(conn, bpID, "default_owned", sccraftSource, gv, run, val, nil, "")
	}
	if stats := anyx.StringMap(bp["item_stats"]); len(stats) > 0 {
		if raw, err := json.Marshal(stats); err == nil {
			_ = UpsertFact(conn, bpID, "item_stats_json", sccraftSource, gv, run, string(raw), nil, "")
		}
	}
	if missions := simplifySccraftMissions(bp["missions"]); len(missions) > 0 {
		if raw, err := json.Marshal(missions); err == nil {
			_ = UpsertFact(conn, bpID, "drop_missions_json", sccraftSource, gv, run, string(raw), nil, "")
		}
	}
}

func applySccraftCraftedItem(conn DBTX, bp map[string]any, name, bpKey, gv string, run *int64) {
	compType := strings.TrimSpace(anyx.String(bp["component_type"]))
	if compType == "" {
		return
	}
	itemType, subType := normalizeScwItemType(compType, "")
	itemID, err := UpsertEntity(conn, "item", name, gv, "", "sccraft-item-"+bpKey)
	if err != nil {
		return
	}
	_ = UpsertAlias(conn, itemID, name, "en", sccraftSource)
	_ = UpsertFact(conn, itemID, "item_type", sccraftSource, gv, run, itemType, nil, "")
	if subType != "" {
		_ = UpsertFact(conn, itemID, "sub_type", sccraftSource, gv, run, subType, nil, "")
	}
	if sz := maybeFloat(bp["component_size"]); sz != nil && *sz > 0 {
		_ = UpsertFact(conn, itemID, "size", sccraftSource, gv, run, "", sz, "")
	}
	if gr := strings.TrimSpace(anyx.String(bp["component_grade"])); gr != "" {
		_ = UpsertFact(conn, itemID, "grade", sccraftSource, gv, run, gr, nil, "")
	}
	if cl := strings.TrimSpace(anyx.String(bp["component_class"])); cl != "" {
		_ = UpsertFact(conn, itemID, "class", sccraftSource, gv, run, cl, nil, "")
	}
	if lk := strings.TrimSpace(anyx.String(bp["loc_key"])); lk != "" {
		_ = UpsertFact(conn, itemID, "loc_key", sccraftSource, gv, run, lk, nil, "")
	}
}

func applySccraftIngredients(conn DBTX, bpID int64, bp map[string]any, gv string, run *int64) error {
	for _, mat := range aggregateSccraftIngredients(bp) {
		matUUID := ""
		if mat.GUID != "" {
			matUUID = "sccraft-mat-" + mat.GUID
		}
		matID, err := UpsertEntity(conn, mat.EntityKind, mat.Name, gv, "", matUUID)
		if err != nil {
			return err
		}
		_ = UpsertAlias(conn, matID, mat.Name, "en", sccraftSource)
		if mat.LocKey != "" {
			_ = UpsertFact(conn, matID, "loc_key", sccraftSource, gv, run, mat.LocKey, nil, "")
		}
		var qtyPtr *float64
		if mat.HasQty {
			q := mat.TotalQty
			qtyPtr = &q
		}
		metaObj := map[string]any{
			"unit":            mat.Unit,
			"ingredient_kind": mat.IngKind,
		}
		if mat.MinQuality > 0 {
			metaObj["min_quality"] = mat.MinQuality
		}
		if len(mat.Slots) > 0 {
			metaObj["slots"] = mat.Slots
		}
		metaBytes, _ := json.Marshal(metaObj)
		_ = InsertRelation(conn, bpID, matID, "blueprint_requires", sccraftSource, gv, qtyPtr, string(metaBytes))
	}
	return nil
}

// ApplySccraftBlueprints writes sc-craft.tools blueprint rows into canonical +
// source staging tables. Multiple slots referencing the same material are
// aggregated so total SCU cost and quality_effects both survive consolidation.
func ApplySccraftBlueprints(conn DBTX, blueprints []map[string]any, runID int64, gameVersion string) (int, error) {
	gv := NormalizeSccraftVersion(gameVersion)
	if gv == "" {
		for _, bp := range blueprints {
			if v := NormalizeSccraftVersion(anyx.String(bp["version"])); v != "" {
				gv = v
				break
			}
		}
	}
	if gv == "" {
		gv = "sccraft-live"
	}
	if err := ClearStagedSource(conn, sccraftSource); err != nil {
		return 0, err
	}
	if err := ClearSourceFactsRelations(conn, sccraftSource, gv); err != nil {
		return 0, err
	}
	if _, err := conn.Exec(`DELETE FROM aliases WHERE source = ?`, sccraftSource); err != nil {
		return 0, err
	}

	run := runID
	count := 0
	for _, bp := range blueprints {
		name := strings.TrimSpace(anyx.String(bp["name"]))
		if name == "" || IsRejectedEntityName(name) {
			continue
		}
		bpSlug := strings.TrimSpace(anyx.String(bp["blueprint_id"]))
		bpKey := anyx.First(bpSlug, anyx.String(bp["id"]), NormalizeCanonicalKey("blueprint", name))
		bpID, err := UpsertEntity(conn, "blueprint", name, gv, bpSlug, "sccraft-bp-"+bpKey)
		if err != nil {
			return count, err
		}
		_ = UpsertAlias(conn, bpID, name, "en", sccraftSource)
		if bpSlug != "" && !strings.EqualFold(bpSlug, name) {
			_ = UpsertAlias(conn, bpID, bpSlug, "en", sccraftSource)
		}
		applySccraftBlueprintFacts(conn, bpID, bp, bpSlug, gv, &run)
		applySccraftCraftedItem(conn, bp, name, bpKey, gv, &run)
		if err := applySccraftIngredients(conn, bpID, bp, gv, &run); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// SyncSccraftPayload applies an in-memory sc-craft.tools blueprint list (tests / offline).
func SyncSccraftPayload(conn *sql.DB, blueprints []map[string]any, gameVersion string) (int, error) {
	gv := NormalizeSccraftVersion(gameVersion)
	runID, err := StartRun(conn, sccraftSource, gv)
	if err != nil {
		return 0, err
	}
	if gv == "" && len(blueprints) > 0 {
		gv = NormalizeSccraftVersion(anyx.String(blueprints[0]["version"]))
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		return ApplySccraftBlueprints(tx, blueprints, runID, gv)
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

// SyncSccraftLive downloads the active sc-craft.tools blueprint snapshot and
// writes it into the database + data/raw cache.
func SyncSccraftLive(conn *sql.DB, repoRoot, channel, version string) (int, error) {
	runID, err := StartRun(conn, sccraftSource, "")
	if err != nil {
		return 0, err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	selected, err := resolveSccraftVersion(client, sccraftBase, channel, version)
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	blueprints, err := sccraftFetchBlueprints(client, sccraftBase, selected.Version)
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	gv := NormalizeSccraftVersion(selected.Version)
	if repoRoot != "" {
		rawDir := filepath.Join(repoRoot, "data", "raw")
		_ = os.MkdirAll(rawDir, 0o755)
		if b, err := json.Marshal(map[string]any{
			"version":    selected.Version,
			"normalized": gv,
			"channel":    selected.Channel,
			"fetched_at": utcNow(),
			"total":      len(blueprints),
			"blueprints": blueprints,
		}); err == nil {
			_ = os.WriteFile(filepath.Join(rawDir, "sccraft-"+gv+".json"), b, 0o644)
		}
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		return ApplySccraftBlueprints(tx, blueprints, runID, gv)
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

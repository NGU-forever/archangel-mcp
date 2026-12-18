package ingest

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	locOrgURL      = "https://ini.42kit.com/orginal/global.ini"
	locFullURL     = "https://ini.42kit.com/full/global.ini"
	locUserAgent   = "SC_Search-ingest/0.1"
	locGameVersion = "localization-full"
	locSource      = "localization"
)

var namePrefixes = []string{
	"vehicle_Name", "vehicle_name", "items_commodities_",
	"item_Name", "item_name_", "mineabletype_",
}

var descPrefixes = []string{"vehicle_Desc", "vehicle_desc"}

// ParseINI parses a localization global.ini into key→value.
func ParseINI(text string) map[string]string {
	text = strings.TrimPrefix(text, "\ufeff")
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		raw := strings.TrimSpace(line)
		if raw == "" || strings.HasPrefix(raw, ";") || strings.HasPrefix(raw, "#") {
			continue
		}
		eq := strings.IndexByte(raw, '=')
		if eq < 0 {
			continue
		}
		out[strings.TrimSpace(raw[:eq])] = strings.TrimSpace(raw[eq+1:])
	}
	return out
}

func isShortName(value string, maxLen int) bool {
	if value == "" || len(value) > maxLen {
		return false
	}
	if strings.Contains(value, "\n") || strings.Contains(value, `\n`) {
		return false
	}
	allDigit := true
	for _, r := range value {
		if r < '0' || r > '9' {
			allDigit = false
			break
		}
	}
	return !allDigit
}

func kindForKey(key string) string {
	lower := strings.ToLower(key)
	if strings.HasPrefix(lower, "vehicle_") {
		return "ship"
	}
	if strings.Contains(lower, "commodit") || strings.HasPrefix(lower, "mineabletype_") {
		return "commodity"
	}
	return "item"
}

type nameIndex struct {
	byKind map[string]map[string][]int64
	byAll  map[string][]int64
	byID   map[int64]string
}

func newNameIndex() *nameIndex {
	return &nameIndex{
		byKind: map[string]map[string][]int64{},
		byAll:  map[string][]int64{},
		byID:   map[int64]string{},
	}
}

func appendUniqueID(ids []int64, id int64) []int64 {
	for _, x := range ids {
		if x == id {
			return ids
		}
	}
	return append(ids, id)
}

func (idx *nameIndex) add(kind string, entityID int64, names ...string) {
	if kind != "" {
		idx.byID[entityID] = kind
	}
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		idx.byAll[key] = appendUniqueID(idx.byAll[key], entityID)
		if kind != "" {
			if idx.byKind[kind] == nil {
				idx.byKind[kind] = map[string][]int64{}
			}
			idx.byKind[kind][key] = appendUniqueID(idx.byKind[kind][key], entityID)
			if kind == "ship" {
				if short, ok := ShipShortKey(name); ok && short != "" {
					idx.byKind[kind][short] = appendUniqueID(idx.byKind[kind][short], entityID)
				}
			}
		}
	}
}

func (idx *nameIndex) lookupKind(kind, name string) []int64 {
	km := idx.byKind[kind]
	if km == nil {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if hits := km[key]; len(hits) > 0 {
		return hits
	}
	if kind == "ship" {
		if short, ok := ShipShortKey(name); ok && short != "" {
			return km[short]
		}
		if norm := NormalizeCanonicalKey("ship", name); norm != "" {
			return km[norm]
		}
	}
	return nil
}

func (idx *nameIndex) lookupAll(name string) []int64 {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return nil
	}
	return idx.byAll[key]
}

func buildNameIndex(conn DBTX) (*nameIndex, error) {
	index := newNameIndex()
	rows, err := conn.Query(`SELECT id, kind, canonical_name FROM entities`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var kind, name string
		if err := rows.Scan(&id, &kind, &name); err != nil {
			rows.Close()
			return nil, err
		}
		index.add(kind, id, name)
	}
	rows.Close()
	arows, err := conn.Query(`SELECT a.entity_id, e.kind, a.alias FROM aliases a JOIN entities e ON e.id = a.entity_id`)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var id int64
		var kind, alias string
		if err := arows.Scan(&id, &kind, &alias); err != nil {
			return nil, err
		}
		index.add(kind, id, alias)
	}
	return index, arows.Err()
}

type locApplier struct {
	conn        DBTX
	runID       int64
	gameVersion string
	enMap       map[string]string
	zhMap       map[string]string
	index       *nameIndex
	keys        map[string]struct{}
}

func (a *locApplier) remember(kind string, entityID int64, names ...string) {
	a.index.add(kind, entityID, names...)
}

func (a *locApplier) ensureKind(english, kind string) ([]int64, error) {
	if hits := a.index.lookupKind(kind, english); len(hits) > 0 {
		return hits, nil
	}
	entityID, err := UpsertEntity(a.conn, kind, english, a.gameVersion, "", "zh-loc-"+kind+"-"+english)
	if err != nil {
		return nil, err
	}
	if err := UpsertAlias(a.conn, entityID, english, "en", locSource); err != nil {
		return nil, err
	}
	a.remember(kind, entityID, english)
	return []int64{entityID}, nil
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func (a *locApplier) applyNamedEntries() (int, error) {
	count := 0
	for key := range a.keys {
		if !hasAnyPrefix(key, namePrefixes) {
			continue
		}
		en, zh := a.enMap[key], a.zhMap[key]
		if en == "" || zh == "" || en == zh {
			continue
		}
		if !isShortName(en, 64) || !isShortName(zh, 80) {
			continue
		}
		kind := kindForKey(key)
		ids, err := a.ensureKind(en, kind)
		if err != nil {
			return count, err
		}
		for _, entityID := range ids {
			if err := UpsertAlias(a.conn, entityID, zh, "zh", locSource); err != nil {
				return count, err
			}
			a.remember(kind, entityID, zh)
			count++
		}
	}
	return count, nil
}

func (a *locApplier) applyVehicleDescriptions() (int, error) {
	count := 0
	for key := range a.keys {
		if !hasAnyPrefix(key, descPrefixes) {
			continue
		}
		zh := a.zhMap[key]
		if zh == "" || len(zh) < 8 {
			continue
		}
		nameKey := strings.ReplaceAll(key, "vehicle_Desc", "vehicle_name")
		nameKey = strings.ReplaceAll(nameKey, "vehicle_desc", "vehicle_name")
		shipEN := a.enMap[nameKey]
		if shipEN == "" {
			shipEN = a.enMap[strings.ReplaceAll(nameKey, "vehicle_name", "vehicle_Name")]
		}
		if shipEN == "" {
			shipEN = a.enMap[nameKey+"_short"]
			if shipEN == "" {
				alt := strings.ReplaceAll(nameKey, "vehicle_name", "vehicle_Name") + "_short"
				shipEN = a.enMap[alt]
			}
		}
		if shipEN == "" || !isShortName(shipEN, 80) {
			continue
		}
		ids, err := a.ensureKind(shipEN, "ship")
		if err != nil {
			return count, err
		}
		runCopy := a.runID
		body := zh
		if len(body) > 4000 {
			body = body[:4000]
		}
		for _, entityID := range ids {
			if err := UpsertFact(a.conn, entityID, "description_zh", locSource, a.gameVersion, &runCopy, body, nil, ""); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

func (a *locApplier) applyMatchedAliases() (int, error) {
	count := 0
	for key := range a.keys {
		if hasAnyPrefix(key, namePrefixes) {
			continue
		}
		en, zh := a.enMap[key], a.zhMap[key]
		if en == "" || zh == "" || en == zh {
			continue
		}
		if !isShortName(en, 64) || !isShortName(zh, 80) {
			continue
		}
		ids := a.index.lookupAll(en)
		if len(ids) == 0 {
			continue
		}
		for _, entityID := range ids {
			if err := UpsertAlias(a.conn, entityID, zh, "zh", locSource); err != nil {
				return count, err
			}
			a.remember(a.index.byID[entityID], entityID, zh)
			count++
		}
	}
	return count, nil
}

// ApplyLocalizationMaps mirrors Python apply_localization_maps.
func ApplyLocalizationMaps(conn DBTX, enMap, zhMap map[string]string, runID int64, gameVersion string) (int, error) {
	if gameVersion == "" {
		gameVersion = locGameVersion
	}
	if err := ClearStagedSource(conn, locSource); err != nil {
		return 0, err
	}
	index, err := buildNameIndex(conn)
	if err != nil {
		return 0, err
	}
	keys := map[string]struct{}{}
	for k := range enMap {
		if _, ok := zhMap[k]; ok {
			keys[k] = struct{}{}
		}
	}
	a := &locApplier{
		conn: conn, runID: runID, gameVersion: gameVersion,
		enMap: enMap, zhMap: zhMap, index: index, keys: keys,
	}
	n1, err := a.applyNamedEntries()
	if err != nil {
		return n1, err
	}
	n2, err := a.applyVehicleDescriptions()
	if err != nil {
		return n1 + n2, err
	}
	n3, err := a.applyMatchedAliases()
	return n1 + n2 + n3, err
}

func loadCachedINIPair(rawDir string) (map[string]string, map[string]string, error) {
	orgPath := filepath.Join(rawDir, "global.orginal.ini")
	zhPath := filepath.Join(rawDir, "global.full.ini")
	orgRaw, err := os.ReadFile(orgPath)
	if err != nil {
		return nil, nil, err
	}
	zhRaw, err := os.ReadFile(zhPath)
	if err != nil {
		return nil, nil, err
	}
	return ParseINI(string(orgRaw)), ParseINI(string(zhRaw)), nil
}

func fetchINIPair(rawDir string, client *http.Client) (map[string]string, map[string]string, error) {
	if client == nil {
		client = &http.Client{Timeout: 180 * time.Second}
	}
	download := func(u string) ([]byte, error) {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", locUserAgent)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, u)
		}
		return io.ReadAll(resp.Body)
	}
	orgRaw, err1 := download(locOrgURL)
	zhRaw, err2 := download(locFullURL)
	if err1 != nil || err2 != nil {
		if cachedEn, cachedZh, cerr := loadCachedINIPair(rawDir); cerr == nil {
			return cachedEn, cachedZh, nil
		}
		if err1 != nil {
			return nil, nil, fmt.Errorf("download failed and no local cache: %w", err1)
		}
		return nil, nil, fmt.Errorf("download failed and no local cache: %w", err2)
	}
	_ = os.MkdirAll(rawDir, 0o755)
	_ = os.WriteFile(filepath.Join(rawDir, "global.orginal.ini"), orgRaw, 0o644)
	_ = os.WriteFile(filepath.Join(rawDir, "global.full.ini"), zhRaw, 0o644)
	return ParseINI(string(orgRaw)), ParseINI(string(zhRaw)), nil
}

// SyncLocalization applies EN/ZH maps (or downloads / uses data/raw cache).
func SyncLocalization(conn *sql.DB, repoRoot string, enMap, zhMap map[string]string) (int, error) {
	runID, err := StartRun(conn, locSource, "")
	if err != nil {
		return 0, err
	}
	if enMap == nil || zhMap == nil {
		rawDir := filepath.Join(repoRoot, "data", "raw")
		enMap, zhMap, err = fetchINIPair(rawDir, nil)
		if err != nil {
			_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
			return 0, err
		}
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		return ApplyLocalizationMaps(tx, enMap, zhMap, runID, locGameVersion)
	})
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	rc := count
	notes := "汉化组 global.ini CC BY-NC-SA 4.0; personal non-commercial use"
	if err := FinishRun(conn, runID, "ok", &rc, notes, locGameVersion); err != nil {
		return count, err
	}
	return count, nil
}

package overlay

import (
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Quote is one resolved overlay row (canonical keys already mapped to local
// entity ids by the mount snapshot).
type Quote struct {
	CommodityID    int64
	TerminalID     int64
	Commodity      string
	Terminal       string
	TerminalSystem string
	Side           string
	Price          float64
	SCU            float64
	ReportedAt     string
	GameVersion    string
	Ship           bool
}

// Snapshot is the read-only, in-memory projection of one overlay package. It
// is rebuilt only when the package file's mtime/size changes.
type Snapshot struct {
	Overlay         *MarketOverlay
	Path            string
	ModTime         time.Time
	Size            int64
	Active          bool
	GameVersion     string
	GeneratedAt     time.Time
	BaseGameVersion string
	BaseFinishedAt  string

	byCommodity map[int64]map[int64]map[string]Quote
	byTerminal  map[int64]map[int64]map[string]Quote
	shipQuotes  map[int64][]Quote
}

var (
	cacheMu    sync.Mutex
	cacheKey   string
	cacheValue *Snapshot
)

// Current returns the live overlay snapshot for db, hot-reloading when the
// file changes. Missing/corrupt packages degrade to nil (base DB only).
func Current(db *sql.DB) *Snapshot {
	path := ResolveOverlayPath()
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		storeSnapshot(fmt.Sprintf("missing|%s", path), nil)
		return nil
	}
	key := fmt.Sprintf("%p|%s|%d|%d", db, path, st.ModTime().UnixNano(), st.Size())
	cacheMu.Lock()
	hit := cacheKey == key
	snap := cacheValue
	cacheMu.Unlock()
	if hit {
		return snap
	}
	loaded := loadSnapshot(db, path, st)
	storeSnapshot(key, loaded)
	return loaded
}

// ResetCache drops the in-memory snapshot (tests and explicit reloads).
func ResetCache() {
	storeSnapshot("", nil)
}

func storeSnapshot(key string, snap *Snapshot) {
	cacheMu.Lock()
	cacheKey = key
	cacheValue = snap
	cacheMu.Unlock()
}

func loadSnapshot(db *sql.DB, path string, st os.FileInfo) *Snapshot {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	ov, err := UnmarshalOverlay(raw)
	if err != nil {
		return nil
	}
	gen, err := time.Parse(time.RFC3339, strings.TrimSpace(ov.GeneratedAt))
	if err != nil {
		return nil
	}
	snap := &Snapshot{
		Overlay: ov, Path: path, ModTime: st.ModTime(), Size: st.Size(),
		GameVersion: ov.GameVersion, GeneratedAt: gen,
		byCommodity: map[int64]map[int64]map[string]Quote{},
		byTerminal:  map[int64]map[int64]map[string]Quote{},
		shipQuotes:  map[int64][]Quote{},
	}
	snap.BaseGameVersion, snap.BaseFinishedAt = latestUEXRun(db)
	snap.Active = overlayIsNewer(gen, snap.BaseFinishedAt, ov.GameVersion, snap.BaseGameVersion)
	if db != nil && snap.Active {
		resolveSnapshot(db, snap)
	}
	return snap
}

func latestUEXRun(db *sql.DB) (gameVersion, finishedAt string) {
	if db == nil {
		return "", ""
	}
	err := db.QueryRow(`
		SELECT COALESCE(game_version, ''), COALESCE(finished_at, '')
		FROM ingest_runs
		WHERE source = 'uex' AND status = 'ok'
		ORDER BY id DESC LIMIT 1
	`).Scan(&gameVersion, &finishedAt)
	if err != nil {
		return "", ""
	}
	return gameVersion, finishedAt
}

func overlayIsNewer(gen time.Time, baseFinished, overlayVersion, baseVersion string) bool {
	if strings.TrimSpace(baseFinished) == "" {
		return true
	}
	bt, err := time.Parse(time.RFC3339, strings.TrimSpace(baseFinished))
	if err != nil {
		return true
	}
	if gen.After(bt) {
		return true
	}
	if gen.Equal(bt) {
		return compareVersion(overlayVersion, baseVersion) >= 0
	}
	return false
}

func compareVersion(a, b string) int {
	ta, tb := versionParts(a), versionParts(b)
	for i := 0; i < len(ta) || i < len(tb); i++ {
		var av, bv int
		if i < len(ta) {
			av = ta[i]
		}
		if i < len(tb) {
			bv = tb[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionParts(v string) []int {
	fields := strings.FieldsFunc(strings.TrimSpace(v), func(r rune) bool { return r < '0' || r > '9' })
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n := 0
		for _, r := range f {
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

func resolveSnapshot(db *sql.DB, snap *Snapshot) {
	commodityKeys := map[string]struct{}{}
	shipKeys := map[string]struct{}{}
	terminalKeys := map[string]struct{}{}
	for _, q := range snap.Overlay.CommodityPrices {
		commodityKeys[q.ItemKey] = struct{}{}
		terminalKeys[q.TerminalKey] = struct{}{}
	}
	for _, q := range snap.Overlay.ShipPurchases {
		shipKeys[q.ShipKey] = struct{}{}
		terminalKeys[q.TerminalKey] = struct{}{}
	}
	commodities := resolveKeys(db, "commodity", commodityKeys)
	ships := resolveKeys(db, "ship", shipKeys)
	terminals := resolveKeys(db, "terminal", terminalKeys)
	names := resolveNames(db, mergeIDs(commodities, ships, terminals))
	systems := resolveSystems(db, terminals)

	for _, q := range snap.Overlay.CommodityPrices {
		cid, tid := commodities[q.ItemKey], terminals[q.TerminalKey]
		if cid == 0 || tid == 0 {
			continue
		}
		addQuote(snap, Quote{
			CommodityID: cid, TerminalID: tid, Commodity: names[cid], Terminal: names[tid],
			TerminalSystem: systems[tid], Side: q.Side, Price: q.Price, SCU: q.SCU,
			ReportedAt: q.ReportedAt, GameVersion: snap.Overlay.GameVersion,
		})
	}
	for _, q := range snap.Overlay.ShipPurchases {
		sid, tid := ships[q.ShipKey], terminals[q.TerminalKey]
		if sid == 0 || tid == 0 {
			continue
		}
		quote := Quote{
			CommodityID: sid, TerminalID: tid, Commodity: names[sid], Terminal: names[tid],
			TerminalSystem: systems[tid], Side: "buy", Price: q.Price,
			ReportedAt: q.ReportedAt, GameVersion: snap.Overlay.GameVersion, Ship: true,
		}
		addQuote(snap, quote)
		snap.shipQuotes[sid] = append(snap.shipQuotes[sid], quote)
	}
	for id := range snap.shipQuotes {
		sort.SliceStable(snap.shipQuotes[id], func(i, j int) bool {
			return snap.shipQuotes[id][i].Price < snap.shipQuotes[id][j].Price
		})
	}
}

func addQuote(snap *Snapshot, q Quote) {
	if q.Commodity == "" {
		return
	}
	byC := snap.byCommodity[q.CommodityID]
	if byC == nil {
		byC = map[int64]map[string]Quote{}
		snap.byCommodity[q.CommodityID] = byC
	}
	byT := byC[q.TerminalID]
	if byT == nil {
		byT = map[string]Quote{}
		byC[q.TerminalID] = byT
	}
	byT[q.Side] = q

	byTerm := snap.byTerminal[q.TerminalID]
	if byTerm == nil {
		byTerm = map[int64]map[string]Quote{}
		snap.byTerminal[q.TerminalID] = byTerm
	}
	bySide := byTerm[q.CommodityID]
	if bySide == nil {
		bySide = map[string]Quote{}
		byTerm[q.CommodityID] = bySide
	}
	bySide[q.Side] = q
}

func resolveKeys(db *sql.DB, kind string, keys map[string]struct{}) map[string]int64 {
	out := map[string]int64{}
	list := make([]string, 0, len(keys))
	for k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			list = append(list, k)
		}
	}
	sort.Strings(list)
	for start := 0; start < len(list); start += 400 {
		end := start + 400
		if end > len(list) {
			end = len(list)
		}
		chunk := list[start:end]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, kind)
		for _, k := range chunk {
			args = append(args, k)
		}
		rows, err := db.Query(`SELECT canonical_key, id FROM entities WHERE kind = ? AND canonical_key IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var key string
			var id int64
			if err := rows.Scan(&key, &id); err == nil {
				out[key] = id
			}
		}
		rows.Close()
	}
	return out
}

func resolveNames(db *sql.DB, ids []int64) map[int64]string {
	out := map[int64]string{}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := db.Query(`SELECT id, canonical_name FROM entities WHERE id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err == nil {
				out[id] = name
			}
		}
		rows.Close()
	}
	return out
}

func resolveSystems(db *sql.DB, terminals map[string]int64) map[int64]string {
	out := map[int64]string{}
	ids := make([]int64, 0, len(terminals))
	for _, id := range terminals {
		ids = append(ids, id)
	}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := db.Query(`SELECT entity_id, system FROM location_directory WHERE entity_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return out
		}
		for rows.Next() {
			var id int64
			var system string
			if err := rows.Scan(&id, &system); err == nil {
				out[id] = system
			}
		}
		rows.Close()
	}
	return out
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func mergeIDs(groups ...map[string]int64) []int64 {
	seen := map[int64]struct{}{}
	out := []int64{}
	for _, g := range groups {
		for _, id := range g {
			if id == 0 {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// EntityQuotes returns every overlay side for one local entity id.
func (s *Snapshot) EntityQuotes(entityID int64) []Quote {
	if s == nil || !s.Active {
		return nil
	}
	byTerm := s.byCommodity[entityID]
	out := make([]Quote, 0, len(byTerm))
	for _, bySide := range byTerm {
		for _, q := range bySide {
			out = append(out, q)
		}
	}
	sortQuotes(out, true)
	return out
}

// EntitySideQuotes returns overlay quotes for one entity + side.
func (s *Snapshot) EntitySideQuotes(entityID int64, side string) []Quote {
	if s == nil || !s.Active {
		return nil
	}
	out := make([]Quote, 0)
	for _, bySide := range s.byCommodity[entityID] {
		if q, ok := bySide[side]; ok {
			out = append(out, q)
		}
	}
	sortQuotes(out, side != "sell")
	return out
}

// TerminalQuotes returns every overlay quote for one terminal id.
func (s *Snapshot) TerminalQuotes(terminalID int64, side string) []Quote {
	if s == nil || !s.Active {
		return nil
	}
	out := make([]Quote, 0)
	for _, bySide := range s.byTerminal[terminalID] {
		for qSide, q := range bySide {
			if side == "" || qSide == side {
				out = append(out, q)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Commodity < out[j].Commodity })
	return out
}

// HasShipPurchases reports whether the overlay carries any ship price.
func (s *Snapshot) HasShipPurchases() bool {
	return s != nil && s.Active && len(s.shipQuotes) > 0
}

// ShipQuotes returns the in-game purchase quotes for one ship id (cheapest first).
func (s *Snapshot) ShipQuotes(shipID int64) []Quote {
	if s == nil || !s.Active {
		return nil
	}
	return append([]Quote(nil), s.shipQuotes[shipID]...)
}

// CommoditySideQuotes returns every active commodity quote matching side ("buy"/"sell").
func (s *Snapshot) CommoditySideQuotes(side string) []Quote {
	if s == nil || !s.Active {
		return nil
	}
	var out []Quote
	for _, terms := range s.byCommodity {
		for _, sides := range terms {
			if q, ok := sides[side]; ok && !q.Ship {
				out = append(out, q)
			}
		}
	}
	return out
}

// BestBuy returns the cheapest overlay buy quote for one entity.
func (s *Snapshot) BestBuy(entityID int64) (Quote, bool) {
	quotes := s.EntitySideQuotes(entityID, "buy")
	if len(quotes) == 0 {
		return Quote{}, false
	}
	return quotes[0], true
}

func sortQuotes(out []Quote, asc bool) {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Price != out[j].Price {
			if asc {
				return out[i].Price < out[j].Price
			}
			return out[i].Price > out[j].Price
		}
		return out[i].Terminal < out[j].Terminal
	})
}

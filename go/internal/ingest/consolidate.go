package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ConsolidateOptions controls the local canonicalization pass.
type ConsolidateOptions struct {
	// RepoRoot locates data/entity_merge_overrides.json and
	// data/consolidate_report.json. Empty keeps the defaults relative to cwd.
	RepoRoot string
	// ReportPath overrides where the diagnostic report is written.
	ReportPath string
}

// ConsolidateResult summarizes one consolidation run.
type ConsolidateResult struct {
	SourceEntities int            `json:"source_entities"`
	Entities       int            `json:"entities"`
	Aliases        int            `json:"aliases"`
	Facts          int            `json:"facts"`
	Relations      int            `json:"relations"`
	Prices         int            `json:"prices"`
	Documents      int            `json:"documents"`
	Dropped        int            `json:"dropped_entities"`
	Dictionary     int            `json:"dictionary_terms"`
	ReportPath     string         `json:"report_path,omitempty"`
	Report         map[string]any `json:"-"`
}

type srcKey struct {
	Source string
	Kind   string
	UID    string
}

type stagedEntity struct {
	Source      string
	UID         string
	Kind        string
	RawName     string
	Slug        string
	GameVersion string
	Extra       string
}

type stagedAlias struct {
	Source    string
	Kind      string
	SourceUID string
	EnName    string
	Alias     string
	Lang      string
}

type stagedFact struct {
	Source      string
	Kind        string
	UID         string
	Key         string
	ValueText   string
	ValueNum    *float64
	Unit        string
	GameVersion string
}

type stagedRelation struct {
	Source      string
	FromKind    string
	FromUID     string
	RelType     string
	ToKind      string
	ToUID       string
	Qty         *float64
	Meta        string
	GameVersion string
}

type stagedPrice struct {
	Source      string
	ItemKind    string
	ItemUID     string
	TerminalUID string
	Side        string
	Price       float64
	SCU         *float64
	ReportedAt  string
	GameVersion string
}

type stagedDoc struct {
	Source      string
	SourceUID   string
	TargetKind  string
	TargetHint  string
	Title       string
	URL         string
	Body        string
	GameVersion string
}

type entityRow struct {
	ID          int64
	Kind        string
	Name        string
	Slug        string
	UUID        string
	GameVersion string
	Primary     string
}

type stagedData struct {
	Entities  []stagedEntity
	Aliases   []stagedAlias
	Facts     []stagedFact
	Relations []stagedRelation
	Prices    []stagedPrice
	Docs      []stagedDoc
}

// Consolidate rebuilds canonical tables from the source staging layer, applies
// deterministic cleaning/alignment, then materializes the serving read models.
// The whole pass runs in one transaction and is idempotent.
func Consolidate(conn *sql.DB, opts ConsolidateOptions) (ConsolidateResult, error) {
	var res ConsolidateResult
	if err := MigrateSchema(conn); err != nil {
		return res, err
	}
	started := time.Now()
	stage := func(name string) {
		if os.Getenv("SC_SEARCH_CONSOLIDATE_DEBUG") == "1" {
			fmt.Fprintf(os.Stderr, "[consolidate] %-18s %s\n", name, time.Since(started).Round(time.Millisecond))
		}
	}
	err := WithTx(conn, func(tx *sql.Tx) error {
		if _, err := ensureStaging(tx); err != nil {
			return fmt.Errorf("ensure staging: %w", err)
		}
		data, err := loadStagedData(tx)
		if err != nil {
			return fmt.Errorf("load staging: %w", err)
		}
		stage("stage")
		if err := clearCanonical(tx); err != nil {
			return fmt.Errorf("clear canonical: %w", err)
		}
		stage("clear")
		align, err := alignEntities(tx, data, opts)
		if err != nil {
			return fmt.Errorf("align entities: %w", err)
		}
		stage("align")
		written, err := rebuildCanonical(tx, data, align)
		if err != nil {
			return fmt.Errorf("rebuild canonical: %w", err)
		}
		stage("rebuild")
		dict, err := buildLocDictionary(tx, data, align)
		if err != nil {
			return fmt.Errorf("loc dictionary: %w", err)
		}
		stage("dictionary")
		if err := materializeServing(tx, opts.RepoRoot); err != nil {
			return fmt.Errorf("materialize serving: %w", err)
		}
		stage("serving")
		// SQLite silently skips CREATE UNIQUE INDEX IF NOT EXISTS when a
		// same-named non-unique index already exists (schema.sql creates one for
		// legacy DBs), so drop it first and create the real unique constraint.
		if _, err := tx.Exec("DROP INDEX IF EXISTS idx_entities_canonical_key"); err != nil {
			return fmt.Errorf("drop canonical index: %w", err)
		}
		if _, err := tx.Exec(`
			CREATE UNIQUE INDEX idx_entities_canonical_key
			ON entities(kind, canonical_key)
		`); err != nil {
			return fmt.Errorf("unique canonical index: %w", err)
		}
		res = ConsolidateResult{
			SourceEntities: len(data.Entities),
			Entities:       written.Entities,
			Aliases:        written.Aliases,
			Facts:          written.Facts,
			Relations:      written.Relations,
			Prices:         written.Prices,
			Documents:      written.Documents,
			Dropped:        len(align.Dropped),
			Dictionary:     dict,
		}
		report, err := writeConsolidateReport(tx, opts, &res, align, data)
		if err != nil {
			return fmt.Errorf("report: %w", err)
		}
		stage("report")
		res.Report = report
		res.ReportPath = reportPath(opts)
		return nil
	})
	return res, err
}

func reportPath(opts ConsolidateOptions) string {
	if opts.ReportPath != "" {
		return opts.ReportPath
	}
	root := opts.RepoRoot
	if root == "" {
		root, _ = os.Getwd()
	}
	return filepath.Join(root, "data", "consolidate_report.json")
}

// loadStagedData reads the write-time source staging layer. Unlike the legacy
// export path it never rewrites staging from canonical, so facts/relations that
// lose per-source arbitration remain available for future re-consolidation.
func loadStagedData(tx *sql.Tx) (stagedData, error) {
	var data stagedData
	rows, err := tx.Query("SELECT source, source_uid, kind, raw_name, COALESCE(slug, ''), game_version, COALESCE(extra_json, '') FROM src_entities")
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var e stagedEntity
		if err := rows.Scan(&e.Source, &e.UID, &e.Kind, &e.RawName, &e.Slug, &e.GameVersion, &e.Extra); err != nil {
			rows.Close()
			return data, err
		}
		data.Entities = append(data.Entities, e)
	}
	rows.Close()
	data.Aliases = loadStagedAliases(tx)
	data.Facts = loadStagedFacts(tx)
	if data.Relations, err = loadStagedRelations(tx); err != nil {
		return data, err
	}
	if data.Prices, err = loadStagedPrices(tx); err != nil {
		return data, err
	}
	data.Docs = loadStagedDocs(tx)
	if err := stageSnapshots(tx); err != nil {
		return data, err
	}
	return data, nil
}

func loadStagedRelations(tx *sql.Tx) ([]stagedRelation, error) {
	var out []stagedRelation
	rows, err := tx.Query("SELECT source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, COALESCE(meta_json, ''), game_version FROM src_relations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r stagedRelation
		var qty sql.NullFloat64
		if err := rows.Scan(&r.Source, &r.FromKind, &r.FromUID, &r.RelType, &r.ToKind, &r.ToUID, &qty, &r.Meta, &r.GameVersion); err != nil {
			return nil, err
		}
		if qty.Valid {
			v := qty.Float64
			r.Qty = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadStagedPrices(tx *sql.Tx) ([]stagedPrice, error) {
	var out []stagedPrice
	rows, err := tx.Query("SELECT source, item_kind, item_uid, terminal_uid, side, price, scu_available, COALESCE(reported_at, ''), game_version FROM src_prices")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p stagedPrice
		var scu sql.NullFloat64
		if err := rows.Scan(&p.Source, &p.ItemKind, &p.ItemUID, &p.TerminalUID, &p.Side, &p.Price, &scu, &p.ReportedAt, &p.GameVersion); err != nil {
			return nil, err
		}
		if scu.Valid {
			v := scu.Float64
			p.SCU = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func loadStagedDocs(tx *sql.Tx) []stagedDoc {
	var out []stagedDoc
	rows, err := tx.Query("SELECT source, source_uid, COALESCE(target_kind, ''), COALESCE(target_hint, ''), title, COALESCE(url, ''), body, game_version FROM src_documents")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d stagedDoc
		if err := rows.Scan(&d.Source, &d.SourceUID, &d.TargetKind, &d.TargetHint, &d.Title, &d.URL, &d.Body, &d.GameVersion); err == nil {
			out = append(out, d)
		}
	}
	return out
}

// ensureStaging exports only the sources that canonical data knows about but
// staging does not (legacy databases, or a source synced before this build).
// Existing staged sources are left untouched, so raw per-source losers survive.
func ensureStaging(tx *sql.Tx) (bool, error) {
	canonical := map[string]struct{}{}
	rows, err := tx.Query(`
		SELECT source FROM facts
		UNION SELECT source FROM aliases
		UNION SELECT source FROM relations
		UNION SELECT source FROM prices
		UNION SELECT source FROM documents
		UNION SELECT source FROM entity_sources
	`)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			rows.Close()
			return false, err
		}
		if source != "" {
			canonical[source] = struct{}{}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	staged := map[string]struct{}{}
	rows, err = tx.Query("SELECT source FROM src_entities UNION SELECT source FROM src_documents")
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			rows.Close()
			return false, err
		}
		staged[source] = struct{}{}
	}
	rows.Close()
	missing := make([]string, 0)
	for source := range canonical {
		if _, ok := staged[source]; !ok {
			missing = append(missing, source)
		}
	}
	if len(missing) == 0 {
		return false, nil
	}
	sort.Strings(missing)
	for _, source := range missing {
		if _, err := stageAllFiltered(tx, source); err != nil {
			return false, err
		}
	}
	return true, nil
}

// stageAllFiltered exports canonical rows for one source (empty = all sources)
// into src_* tables. Each row keeps its original source, source uid, version and
// provenance so consolidate can rebuild without losing traceability.
func stageAllFiltered(tx *sql.Tx, only string) (stagedData, error) {
	for _, table := range []string{
		"src_snapshots", "src_entities", "src_aliases", "src_facts",
		"src_relations", "src_prices", "src_documents",
	} {
		if only == "" {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return stagedData{}, err
			}
			continue
		}
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE source = ?", only); err != nil {
			return stagedData{}, err
		}
	}

	var ents []entityRow
	rows, err := tx.Query("SELECT id, kind, canonical_name, COALESCE(slug, ''), COALESCE(uuid, ''), game_version, primary_source FROM entities ORDER BY id")
	if err != nil {
		return stagedData{}, err
	}
	for rows.Next() {
		var e entityRow
		if err := rows.Scan(&e.ID, &e.Kind, &e.Name, &e.Slug, &e.UUID, &e.GameVersion, &e.Primary); err != nil {
			rows.Close()
			return stagedData{}, err
		}
		ents = append(ents, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return stagedData{}, err
	}
	rows.Close()

	// Lineage: entity -> source -> source uid.
	lineage := map[int64]map[string]string{}
	rows, err = tx.Query("SELECT entity_id, source, source_uid FROM entity_sources")
	if err != nil {
		return stagedData{}, err
	}
	for rows.Next() {
		var id int64
		var source, uid string
		if err := rows.Scan(&id, &source, &uid); err != nil {
			rows.Close()
			return stagedData{}, err
		}
		if lineage[id] == nil {
			lineage[id] = map[string]string{}
		}
		lineage[id][source] = uid
	}
	rows.Close()

	// Which sources contribute data to each entity?
	srcOf := map[int64]map[string]struct{}{}
	add := func(id int64, source string) {
		if id == 0 || source == "" {
			return
		}
		if only != "" && source != only {
			return
		}
		if srcOf[id] == nil {
			srcOf[id] = map[string]struct{}{}
		}
		srcOf[id][source] = struct{}{}
	}
	collect := func(query string) error {
		rs, err := tx.Query(query)
		if err != nil {
			return err
		}
		defer rs.Close()
		for rs.Next() {
			var id int64
			var source string
			if err := rs.Scan(&id, &source); err != nil {
				return err
			}
			add(id, source)
		}
		return rs.Err()
	}
	for _, q := range []string{
		"SELECT DISTINCT entity_id, source FROM facts",
		"SELECT DISTINCT entity_id, source FROM aliases",
		"SELECT DISTINCT from_id, source FROM relations",
		"SELECT DISTINCT to_id, source FROM relations",
		"SELECT DISTINCT commodity_entity_id, source FROM prices",
		"SELECT DISTINCT terminal_entity_id, source FROM prices",
		"SELECT DISTINCT entity_id, source FROM documents WHERE entity_id IS NOT NULL",
	} {
		if err := collect(q); err != nil {
			return stagedData{}, err
		}
	}

	entityByID := map[int64]entityRow{}
	uidByEntitySource := map[int64]map[string]string{}
	entityUID := func(e entityRow) string {
		if s := strings.TrimSpace(e.UUID); s != "" {
			return s
		}
		if s := strings.TrimSpace(e.Slug); s != "" {
			return s
		}
		key := NormalizeCanonicalKey(e.Kind, e.Name)
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(e.Name))
		}
		return "name:" + key
	}
	insertEnt, err := tx.Prepare(`
		INSERT OR IGNORE INTO src_entities (source, source_uid, kind, raw_name, slug, game_version, extra_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stagedData{}, err
	}
	defer insertEnt.Close()

	extraFor := func(e entityRow) string {
		raw, _ := json.Marshal(map[string]any{"uuid": e.UUID, "primary_source": e.Primary})
		return string(raw)
	}

	for _, e := range ents {
		entityByID[e.ID] = e
		sources := map[string]struct{}{}
		for s := range srcOf[e.ID] {
			sources[s] = struct{}{}
		}
		for s := range lineage[e.ID] {
			sources[s] = struct{}{}
		}
		if len(sources) == 0 {
			if e.Primary != "" {
				sources[e.Primary] = struct{}{}
			} else {
				sources["unknown"] = struct{}{}
			}
		}
		srcList := make([]string, 0, len(sources))
		for s := range sources {
			srcList = append(srcList, s)
		}
		sort.Strings(srcList)
		for _, source := range srcList {
			if only != "" && source != only {
				continue
			}
			uid := e.UIDFallback(source, lineage, entityUID)
			if uid == "" {
				continue
			}
			if uidByEntitySource[e.ID] == nil {
				uidByEntitySource[e.ID] = map[string]string{}
			}
			uidByEntitySource[e.ID][source] = uid
			if _, err := insertEnt.Exec(source, uid, e.Kind, e.Name, nullStr(e.Slug), e.GameVersion, extraFor(e)); err != nil {
				return stagedData{}, err
			}
		}
	}

	data := stagedData{}
	rows, err = tx.Query("SELECT source, source_uid, kind, raw_name, COALESCE(slug, ''), game_version, COALESCE(extra_json, '') FROM src_entities")
	if err != nil {
		return stagedData{}, err
	}
	for rows.Next() {
		var e stagedEntity
		if err := rows.Scan(&e.Source, &e.UID, &e.Kind, &e.RawName, &e.Slug, &e.GameVersion, &e.Extra); err != nil {
			rows.Close()
			return stagedData{}, err
		}
		data.Entities = append(data.Entities, e)
	}
	rows.Close()

	uidOf := func(entityID int64, source string) string {
		if m := uidByEntitySource[entityID]; m != nil {
			if uid := m[source]; uid != "" {
				return uid
			}
		}
		if e, ok := entityByID[entityID]; ok {
			return e.UIDFallback(source, lineage, entityUID)
		}
		return ""
	}

	// Facts.
	rows, err = tx.Query("SELECT entity_id, key, COALESCE(value_text, ''), value_num, COALESCE(unit, ''), source, game_version FROM facts")
	if err != nil {
		return stagedData{}, err
	}
	insertFact, err := tx.Prepare("INSERT INTO src_facts (source, kind, source_uid, key, value_text, value_num, unit, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return stagedData{}, err
	}
	for rows.Next() {
		var eid int64
		var key, text, unit, source, gv string
		var num sql.NullFloat64
		if err := rows.Scan(&eid, &key, &text, &num, &unit, &source, &gv); err != nil {
			insertFact.Close()
			rows.Close()
			return stagedData{}, err
		}
		e, ok := entityByID[eid]
		if !ok {
			continue
		}
		if only != "" && source != only {
			continue
		}
		uid := uidOf(eid, source)
		if uid == "" {
			continue
		}
		var numPtr *float64
		if num.Valid {
			v := num.Float64
			numPtr = &v
		}
		if _, err := insertFact.Exec(source, e.Kind, uid, key, nullStr(text), numPtr, nullStr(unit), gv); err != nil {
			insertFact.Close()
			rows.Close()
			return stagedData{}, err
		}
	}
	rows.Close()
	insertFact.Close()

	// Aliases.
	rows, err = tx.Query(`
		SELECT a.source, e.kind, a.alias, a.lang, e.canonical_name, e.id
		FROM aliases a JOIN entities e ON e.id = a.entity_id
	`)
	if err != nil {
		return stagedData{}, err
	}
	insertAlias, err := tx.Prepare("INSERT OR IGNORE INTO src_aliases (source, kind, source_uid, en_name, alias, lang) VALUES (?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return stagedData{}, err
	}
	for rows.Next() {
		var source, kind, alias, lang, en string
		var eid int64
		if err := rows.Scan(&source, &kind, &alias, &lang, &en, &eid); err != nil {
			insertAlias.Close()
			rows.Close()
			return stagedData{}, err
		}
		if only != "" && source != only {
			continue
		}
		uid := uidOf(eid, source)
		if uid == "" {
			continue
		}
		if _, err := insertAlias.Exec(source, kind, uid, en, alias, lang); err != nil {
			insertAlias.Close()
			rows.Close()
			return stagedData{}, err
		}
	}
	rows.Close()
	insertAlias.Close()

	data.Aliases = loadStagedAliases(tx)
	data.Facts = loadStagedFacts(tx)
	data.Relations, err = stageRelations(tx, uidOf, only)
	if err != nil {
		return stagedData{}, err
	}
	data.Prices, err = stagePrices(tx, uidOf, only)
	if err != nil {
		return stagedData{}, err
	}
	data.Docs = stageDocuments(tx, uidOf, only)
	if err := stageSnapshots(tx); err != nil {
		return stagedData{}, err
	}
	return data, nil
}

func (e entityRow) UIDFallback(source string, lineage map[int64]map[string]string, entityUID func(entityRow) string) string {
	if m := lineage[e.ID]; m != nil {
		if uid := m[source]; uid != "" {
			return uid
		}
	}
	return entityUID(e)
}

func loadStagedAliases(tx *sql.Tx) []stagedAlias {
	var out []stagedAlias
	rows, err := tx.Query("SELECT source, kind, source_uid, en_name, alias, lang FROM src_aliases")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a stagedAlias
		if err := rows.Scan(&a.Source, &a.Kind, &a.SourceUID, &a.EnName, &a.Alias, &a.Lang); err == nil {
			out = append(out, a)
		}
	}
	return out
}

func loadStagedFacts(tx *sql.Tx) []stagedFact {
	var out []stagedFact
	rows, err := tx.Query("SELECT source, kind, source_uid, key, COALESCE(value_text, ''), value_num, COALESCE(unit, ''), game_version FROM src_facts")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f stagedFact
		var num sql.NullFloat64
		if err := rows.Scan(&f.Source, &f.Kind, &f.UID, &f.Key, &f.ValueText, &num, &f.Unit, &f.GameVersion); err == nil {
			if num.Valid {
				v := num.Float64
				f.ValueNum = &v
			}
			out = append(out, f)
		}
	}
	return out
}

func stageRelations(tx *sql.Tx, uidOf func(int64, string) string, only string) ([]stagedRelation, error) {
	var out []stagedRelation
	rows, err := tx.Query(`
		SELECT r.source, fe.kind, r.from_id, r.rel_type, te.kind, r.to_id, r.qty, COALESCE(r.meta_json, ''), r.game_version
		FROM relations r
		JOIN entities fe ON fe.id = r.from_id
		JOIN entities te ON te.id = r.to_id
	`)
	if err != nil {
		return nil, err
	}
	insert, err := tx.Prepare("INSERT INTO src_relations (source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, meta_json, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return nil, err
	}
	defer insert.Close()
	for rows.Next() {
		var r stagedRelation
		var fromID, toID int64
		var qty sql.NullFloat64
		if err := rows.Scan(&r.Source, &r.FromKind, &fromID, &r.RelType, &r.ToKind, &toID, &qty, &r.Meta, &r.GameVersion); err != nil {
			rows.Close()
			return nil, err
		}
		if only != "" && r.Source != only {
			continue
		}
		r.FromUID = uidOf(fromID, r.Source)
		r.ToUID = uidOf(toID, r.Source)
		if r.FromUID == "" || r.ToUID == "" {
			continue
		}
		if qty.Valid {
			v := qty.Float64
			r.Qty = &v
		}
		if _, err := insert.Exec(r.Source, r.FromKind, r.FromUID, r.RelType, r.ToKind, r.ToUID, r.Qty, nullStr(r.Meta), r.GameVersion); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	load, err := tx.Query("SELECT source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, COALESCE(meta_json, ''), game_version FROM src_relations")
	if err != nil {
		return nil, err
	}
	defer load.Close()
	for load.Next() {
		var r stagedRelation
		var qty sql.NullFloat64
		if err := load.Scan(&r.Source, &r.FromKind, &r.FromUID, &r.RelType, &r.ToKind, &r.ToUID, &qty, &r.Meta, &r.GameVersion); err == nil {
			if qty.Valid {
				v := qty.Float64
				r.Qty = &v
			}
			out = append(out, r)
		}
	}
	return out, load.Err()
}

func stagePrices(tx *sql.Tx, uidOf func(int64, string) string, only string) ([]stagedPrice, error) {
	var out []stagedPrice
	rows, err := tx.Query(`
		SELECT p.source, c.kind, p.commodity_entity_id, p.terminal_entity_id, p.side, p.price,
		       p.scu_available, COALESCE(p.reported_at, ''), p.game_version
		FROM prices p
		JOIN entities c ON c.id = p.commodity_entity_id
		JOIN entities t ON t.id = p.terminal_entity_id
	`)
	if err != nil {
		return nil, err
	}
	insert, err := tx.Prepare("INSERT OR IGNORE INTO src_prices (source, item_kind, item_uid, terminal_uid, side, price, scu_available, reported_at, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return nil, err
	}
	defer insert.Close()
	for rows.Next() {
		var p stagedPrice
		var itemID, terminalID int64
		var scu sql.NullFloat64
		if err := rows.Scan(&p.Source, &p.ItemKind, &itemID, &terminalID, &p.Side, &p.Price, &scu, &p.ReportedAt, &p.GameVersion); err != nil {
			rows.Close()
			return nil, err
		}
		if only != "" && p.Source != only {
			continue
		}
		p.ItemUID = uidOf(itemID, p.Source)
		p.TerminalUID = uidOf(terminalID, p.Source)
		if p.ItemUID == "" || p.TerminalUID == "" {
			continue
		}
		if scu.Valid {
			v := scu.Float64
			p.SCU = &v
		}
		if _, err := insert.Exec(p.Source, p.ItemKind, p.ItemUID, p.TerminalUID, p.Side, p.Price, p.SCU, nullStr(p.ReportedAt), p.GameVersion); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	load, err := tx.Query("SELECT source, item_kind, item_uid, terminal_uid, side, price, scu_available, COALESCE(reported_at, ''), game_version FROM src_prices")
	if err != nil {
		return nil, err
	}
	defer load.Close()
	for load.Next() {
		var p stagedPrice
		var scu sql.NullFloat64
		if err := load.Scan(&p.Source, &p.ItemKind, &p.ItemUID, &p.TerminalUID, &p.Side, &p.Price, &scu, &p.ReportedAt, &p.GameVersion); err == nil {
			if scu.Valid {
				v := scu.Float64
				p.SCU = &v
			}
			out = append(out, p)
		}
	}
	return out, load.Err()
}

func stageDocuments(tx *sql.Tx, uidOf func(int64, string) string, only string) []stagedDoc {
	var out []stagedDoc
	rows, err := tx.Query(`
		SELECT d.source, d.entity_id, d.title, COALESCE(d.url, ''), d.body, d.game_version,
		       COALESCE(e.kind, ''), COALESCE(e.canonical_name, '')
		FROM documents d LEFT JOIN entities e ON e.id = d.entity_id
	`)
	if err != nil {
		return out
	}
	defer rows.Close()
	insert, err := tx.Prepare("INSERT OR IGNORE INTO src_documents (source, source_uid, target_kind, target_hint, title, url, body, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return out
	}
	defer insert.Close()
	for rows.Next() {
		var d stagedDoc
		var eid sql.NullInt64
		var kind, hint string
		if err := rows.Scan(&d.Source, &eid, &d.Title, &d.URL, &d.Body, &d.GameVersion, &kind, &hint); err != nil {
			continue
		}
		if only != "" && d.Source != only {
			continue
		}
		if eid.Valid {
			d.SourceUID = uidOf(eid.Int64, d.Source)
		}
		if d.SourceUID == "" {
			d.SourceUID = "title:" + NormalizeCanonicalKey(kind, d.Title)
			if d.SourceUID == "title:" {
				d.SourceUID = "title:" + strings.ToLower(strings.TrimSpace(d.Title))
			}
		}
		d.TargetKind = kind
		d.TargetHint = hint
		if _, err := insert.Exec(d.Source, d.SourceUID, nullStr(d.TargetKind), nullStr(d.TargetHint), d.Title, nullStr(d.URL), d.Body, d.GameVersion); err != nil {
			continue
		}
		out = append(out, d)
	}
	return out
}

func stageSnapshots(tx *sql.Tx) error {
	rows, err := tx.Query(`
		SELECT r.source, r.game_version, r.started_at
		FROM ingest_runs r
		INNER JOIN (SELECT source, MAX(id) AS max_id FROM ingest_runs GROUP BY source) latest
		  ON latest.max_id = r.id
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var source string
		var gv, started sql.NullString
		if err := rows.Scan(&source, &gv, &started); err != nil {
			return err
		}
		var count int
		_ = tx.QueryRow("SELECT COUNT(*) FROM src_entities WHERE source = ?", source).Scan(&count)
		if _, err := tx.Exec(`
			INSERT INTO src_snapshots (source, game_version, fetched_at, record_count)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(source) DO UPDATE SET
			  game_version = excluded.game_version,
			  fetched_at = excluded.fetched_at,
			  record_count = excluded.record_count
		`, source, gv.String, started.String, count); err != nil {
			return err
		}
	}
	return rows.Err()
}

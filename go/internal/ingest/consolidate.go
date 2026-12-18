package ingest

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
		activeVer := resolveActiveGameVersion(tx)
		stage("stage")
		if err := clearCanonical(tx); err != nil {
			return fmt.Errorf("clear canonical: %w", err)
		}
		stage("clear")
		align, err := alignEntities(tx, data, opts, activeVer)
		if err != nil {
			return fmt.Errorf("align entities: %w", err)
		}
		stage("align")
		written, err := rebuildCanonical(tx, data, align, activeVer)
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
		if err := updateDBMeta(tx, activeVer); err != nil {
			return fmt.Errorf("update db_meta: %w", err)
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
	rows, err := tx.Query("SELECT source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, COALESCE(meta_json, ''), game_version FROM src_relations WHERE source != 'consolidate'")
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
		if source != "" && source != "consolidate" && source != "localization_legacy" && source != "derived" {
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

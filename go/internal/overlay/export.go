package overlay

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ExportOptions controls one CI/one-shot overlay export.
type ExportOptions struct {
	OutDir string
	// BaseURL is the public directory that will host the package. The manifest
	// records <BaseURL>/market_overlay.json.gz.
	BaseURL string
	// Now overrides the generation timestamp (tests).
	Now func() time.Time
}

// Export reads the latest UEX snapshot from the knowledge DB and writes
// market_overlay.json.gz + manifest.json atomically into opts.OutDir.
func Export(db *sql.DB, opts ExportOptions) (*Manifest, error) {
	if db == nil {
		return nil, fmt.Errorf("overlay export: nil db")
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		return nil, fmt.Errorf("overlay export: output dir is required")
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	gameVersion, err := latestExportedGameVersion(db)
	if err != nil {
		return nil, err
	}
	prices, err := exportCommodityPrices(db, gameVersion)
	if err != nil {
		return nil, err
	}
	ships, err := exportShipPurchases(db, gameVersion)
	if err != nil {
		return nil, err
	}
	ov := &MarketOverlay{
		SchemaVersion:   SchemaVersion,
		Source:          "uex",
		GameVersion:     gameVersion,
		GeneratedAt:     now().UTC().Truncate(time.Second).Format(time.RFC3339),
		CommodityPrices: prices,
		ShipPurchases:   ships,
	}
	data, sha, err := MarshalOverlay(ov)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = BaseURL()
	}
	manifest := &Manifest{
		SchemaVersion: SchemaVersion,
		GameVersion:   gameVersion,
		GeneratedAt:   ov.GeneratedAt,
		RowCount:      ov.RowCount(),
		SHA256:        sha,
		URL:           base + "/" + OverlayFileName,
	}
	manifestRaw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	if err := atomicWrite(filepath.Join(outDir, OverlayFileName), data, 0o644); err != nil {
		return nil, err
	}
	if err := atomicWrite(filepath.Join(outDir, ManifestFileName), append(manifestRaw, '\n'), 0o644); err != nil {
		return nil, err
	}
	return manifest, nil
}

func latestExportedGameVersion(db *sql.DB) (string, error) {
	var gv string
	err := db.QueryRow(`
		SELECT COALESCE(game_version, '')
		FROM ingest_runs
		WHERE source = 'uex' AND status = 'ok'
		ORDER BY id DESC LIMIT 1
	`).Scan(&gv)
	if err == sql.ErrNoRows || (err == nil && strings.TrimSpace(gv) == "") {
		err = db.QueryRow(`
			SELECT COALESCE(game_version, '')
			FROM prices WHERE source = 'uex' AND game_version != ''
			ORDER BY id DESC LIMIT 1
		`).Scan(&gv)
	}
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("overlay export: no UEX snapshot in DB (run ingest sync uex)")
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(gv) == "" {
		return "", fmt.Errorf("overlay export: UEX game_version is empty")
	}
	return strings.TrimSpace(gv), nil
}

const exportPricesSQL = `
	SELECT c.canonical_key, t.canonical_key, p.side, p.price,
	       COALESCE(p.scu_available, 0), COALESCE(p.reported_at, '')
	FROM prices p
	JOIN entities c ON c.id = p.commodity_entity_id
	JOIN entities t ON t.id = p.terminal_entity_id
	WHERE p.source = 'uex' AND p.game_version = ?
	  AND c.kind = 'commodity' AND t.kind = 'terminal'
	  AND c.canonical_key != '' AND t.canonical_key != ''
	  AND p.price > 0
	ORDER BY c.canonical_key, t.canonical_key, p.side
`

const exportShipsSQL = `
	SELECT c.canonical_key, t.canonical_key, p.price, COALESCE(p.reported_at, '')
	FROM prices p
	JOIN entities c ON c.id = p.commodity_entity_id
	JOIN entities t ON t.id = p.terminal_entity_id
	WHERE p.source = 'uex' AND p.game_version = ? AND p.side = 'buy'
	  AND c.kind = 'ship' AND t.kind = 'terminal'
	  AND c.canonical_key != '' AND t.canonical_key != ''
	  AND p.price > 0
	ORDER BY c.canonical_key, p.price
`

func exportCommodityPrices(db *sql.DB, gameVersion string) ([]PriceQuote, error) {
	rows, err := db.Query(exportPricesSQL, gameVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PriceQuote{}
	for rows.Next() {
		var q PriceQuote
		if err := rows.Scan(&q.ItemKey, &q.TerminalKey, &q.Side, &q.Price, &q.SCU, &q.ReportedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func exportShipPurchases(db *sql.DB, gameVersion string) ([]VehicleQuote, error) {
	rows, err := db.Query(exportShipsSQL, gameVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VehicleQuote{}
	for rows.Next() {
		var q VehicleQuote
		if err := rows.Scan(&q.ShipKey, &q.TerminalKey, &q.Price, &q.ReportedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

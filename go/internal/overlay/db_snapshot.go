package overlay

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// DBSchemaVersion is the wire contract version for db_manifest.json.
	DBSchemaVersion = 1
	// DBFileName is the installed SQLite knowledge base file name.
	DBFileName = "sc_knowledge.sqlite"
	// DBPackageFileName is the gzip-compressed SQLite asset name on GitHub Releases.
	DBPackageFileName = "sc_knowledge.sqlite.gz"
	// DBManifestFileName is the remote manifest file name.
	DBManifestFileName = "db_manifest.json"
	// LocalDBManifestFileName caches the last accepted DB manifest locally.
	LocalDBManifestFileName = "sc_knowledge.manifest.json"
	// DefaultDBBaseURL points to the rolling GitHub Releases data-latest assets.
	DefaultDBBaseURL = "https://github.com/NGU-forever/archangel-mcp/releases/download/data-latest"

	maxDBPackageBytes = 256 << 20
	maxDBRawBytes     = 512 << 20
)

var sqliteMagicHeader = []byte("SQLite format 3\x00")

// DBManifest describes one published sc_knowledge.sqlite.gz snapshot.
type DBManifest struct {
	SchemaVersion    int    `json:"schema_version"`
	MinSchemaVersion int    `json:"min_schema_version,omitempty"`
	GameVersion      string `json:"game_version"`
	GeneratedAt      string `json:"generated_at"`
	EntityCount      int    `json:"entity_count"`
	RawBytes         int64  `json:"raw_bytes"`
	GzipBytes        int64  `json:"gzip_bytes"`
	RawSHA256        string `json:"raw_sha256"`
	GzipSHA256       string `json:"gzip_sha256"`
	URL              string `json:"url"`
}

// DBExportOptions controls `sc-search ingest export-db`.
type DBExportOptions struct {
	OutDir  string
	BaseURL string
}

// DBUpdateOptions controls `sc-search update --db`.
type DBUpdateOptions struct {
	ManifestURL string
	DataDir     string
	Client      *http.Client
}

// DBUpdateResult summarizes a DB snapshot update or up-to-date no-op.
type DBUpdateResult struct {
	Status       string `json:"status"`
	GameVersion  string `json:"game_version"`
	GeneratedAt  string `json:"generated_at"`
	EntityCount  int    `json:"entity_count"`
	RawSHA256    string `json:"raw_sha256"`
	GzipBytes    int64  `json:"gzip_bytes"`
	RawBytes     int64  `json:"raw_bytes"`
	Path         string `json:"path"`
	ManifestPath string `json:"manifest_path"`
}

// DBBaseURL returns the configured DB release base URL without trailing slash.
func DBBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("SC_SEARCH_DB_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return DefaultDBBaseURL
}

// DBManifestURL returns the configured DB manifest URL.
func DBManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("SC_SEARCH_DB_MANIFEST_URL")); v != "" {
		return v
	}
	return DBBaseURL() + "/" + DBManifestFileName
}

// NormalizeDBManifestURL accepts a full db_manifest.json URL, a .sqlite.gz URL,
// or a release/mirror base directory and returns the manifest URL.
func NormalizeDBManifestURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return DBManifestURL()
	}
	if strings.HasSuffix(v, ".json") {
		return v
	}
	if strings.HasSuffix(v, DBPackageFileName) {
		return strings.TrimSuffix(v, DBPackageFileName) + DBManifestFileName
	}
	return strings.TrimRight(v, "/") + "/" + DBManifestFileName
}

// ExportDBSnapshot copies srcDBPath, strips build-time src_* staging tables,
// VACUUMs, gzip-compresses into sc_knowledge.sqlite.gz, and writes db_manifest.json.
func ExportDBSnapshot(srcDBPath string, opts DBExportOptions) (*DBManifest, error) {
	if strings.TrimSpace(srcDBPath) == "" {
		return nil, fmt.Errorf("export-db: source db path is required")
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		outDir = "dist/db"
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp(outDir, ".export-db-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	staged := filepath.Join(tmpDir, DBFileName)
	if err := copyFile(srcDBPath, staged); err != nil {
		return nil, fmt.Errorf("export-db: copy source db: %w", err)
	}
	gameVersion, entityCount, err := stripStagingAndInspect(staged)
	if err != nil {
		return nil, fmt.Errorf("export-db: prepare snapshot: %w", err)
	}
	rawSHA, rawBytes, err := fileSHA256AndSize(staged)
	if err != nil {
		return nil, fmt.Errorf("export-db: hash raw db: %w", err)
	}
	pkgPath := filepath.Join(outDir, DBPackageFileName)
	gzipSHA, gzipBytes, err := gzipFileAtomic(staged, pkgPath)
	if err != nil {
		return nil, fmt.Errorf("export-db: compress db: %w", err)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = DBBaseURL()
	}
	manifest := &DBManifest{
		SchemaVersion:    DBSchemaVersion,
		MinSchemaVersion: DBSchemaVersion,
		GameVersion:      gameVersion,
		GeneratedAt:      time.Now().UTC().Format(time.RFC3339),
		EntityCount:      entityCount,
		RawBytes:         rawBytes,
		GzipBytes:        gzipBytes,
		RawSHA256:        rawSHA,
		GzipSHA256:       gzipSHA,
		URL:              baseURL + "/" + DBPackageFileName,
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(filepath.Join(outDir, DBManifestFileName), append(rawManifest, '\n'), 0o644); err != nil {
		return nil, err
	}
	return manifest, nil
}

// UpdateDB downloads db_manifest.json, compares raw_sha256 against the local
// SQLite file, verifies gzip/raw digests and SQLite integrity, and atomically
// swaps sc_knowledge.sqlite.
func UpdateDB(opts DBUpdateOptions) (*DBUpdateResult, error) {
	manifestURL := NormalizeDBManifestURL(opts.ManifestURL)
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = ResolveDataDir()
	}
	if dataDir == "" {
		return nil, fmt.Errorf("db update: cannot resolve data dir; pass --data-dir or SC_SEARCH_DB")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	manifestRaw, err := fetchBytes(client, manifestURL, maxManifestBytes, 15*time.Second)
	if err != nil {
		return nil, fmt.Errorf("db update: manifest: %w", err)
	}
	manifest, err := DecodeDBManifest(manifestRaw)
	if err != nil {
		return nil, err
	}
	targetPath := filepath.Join(dataDir, DBFileName)
	manifestPath := filepath.Join(dataDir, LocalDBManifestFileName)
	if localSHA, _, err := fileSHA256AndSize(targetPath); err == nil && localSHA == manifest.RawSHA256 {
		return &DBUpdateResult{
			Status: "up-to-date", GameVersion: manifest.GameVersion,
			GeneratedAt: manifest.GeneratedAt, EntityCount: manifest.EntityCount,
			RawSHA256: manifest.RawSHA256, GzipBytes: manifest.GzipBytes, RawBytes: manifest.RawBytes,
			Path: targetPath, ManifestPath: manifestPath,
		}, nil
	}
	packageURL, err := resolveURL(manifestURL, manifest.URL)
	if err != nil {
		return nil, fmt.Errorf("db update: package url: %w", err)
	}
	tmpDB := targetPath + ".tmp"
	_ = os.Remove(tmpDB)
	defer os.Remove(tmpDB)

	if err := downloadAndExtractDB(client, packageURL, tmpDB, manifest); err != nil {
		return nil, err
	}
	if err := verifySQLiteSnapshot(tmpDB, manifest.EntityCount); err != nil {
		return nil, err
	}
	// Keep one rollback copy of the previous local DB before replacing it.
	if _, statErr := os.Stat(targetPath); statErr == nil {
		_ = copyFile(targetPath, targetPath+".bak")
	}
	if err := os.Rename(tmpDB, targetPath); err != nil {
		return nil, fmt.Errorf("db update: atomic replace: %w", err)
	}
	// Remove stale WAL/SHM sidecars if any existed from older write sessions.
	_ = os.Remove(targetPath + "-wal")
	_ = os.Remove(targetPath + "-shm")
	if err := atomicWrite(manifestPath, append(manifestRaw, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("db update: cache manifest: %w", err)
	}
	return &DBUpdateResult{
		Status: "updated", GameVersion: manifest.GameVersion,
		GeneratedAt: manifest.GeneratedAt, EntityCount: manifest.EntityCount,
		RawSHA256: manifest.RawSHA256, GzipBytes: manifest.GzipBytes, RawBytes: manifest.RawBytes,
		Path: targetPath, ManifestPath: manifestPath,
	}, nil
}

// DecodeDBManifest parses and validates db_manifest.json.
func DecodeDBManifest(raw []byte) (*DBManifest, error) {
	var m DBManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("db manifest json: %w", err)
	}
	if m.MinSchemaVersion > 0 {
		if m.MinSchemaVersion > DBSchemaVersion {
			return nil, fmt.Errorf("db manifest requires schema_version>=%d (current client supports %d); please upgrade sc-search", m.MinSchemaVersion, DBSchemaVersion)
		}
	} else if m.SchemaVersion != DBSchemaVersion {
		return nil, fmt.Errorf("db manifest schema_version=%d unsupported (want %d)", m.SchemaVersion, DBSchemaVersion)
	}
	m.RawSHA256 = strings.ToLower(strings.TrimSpace(m.RawSHA256))
	m.GzipSHA256 = strings.ToLower(strings.TrimSpace(m.GzipSHA256))
	if len(m.RawSHA256) != 64 || len(m.GzipSHA256) != 64 {
		return nil, fmt.Errorf("db manifest missing valid sha256 digests")
	}
	if strings.TrimSpace(m.URL) == "" {
		return nil, fmt.Errorf("db manifest missing url")
	}
	return &m, nil
}

func stripStagingAndInspect(dbPath string) (string, int, error) {
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	stmts := []string{
		"DROP TABLE IF EXISTS src_entities",
		"DROP TABLE IF EXISTS src_aliases",
		"DROP TABLE IF EXISTS src_facts",
		"DROP TABLE IF EXISTS src_relations",
		"DROP TABLE IF EXISTS src_prices",
		"DROP TABLE IF EXISTS src_documents",
		"DROP TABLE IF EXISTS src_snapshots",
		"VACUUM",
	}
	for _, stmt := range stmts {
		if _, err := conn.Exec(stmt); err != nil {
			return "", 0, fmt.Errorf("%s: %w", stmt, err)
		}
	}
	var entityCount int
	if err := conn.QueryRow("SELECT COUNT(*) FROM entities").Scan(&entityCount); err != nil {
		return "", 0, fmt.Errorf("count entities: %w", err)
	}
	var gameVersion string
	_ = conn.QueryRow(`SELECT COALESCE(value, '') FROM db_meta WHERE key = 'active_game_version'`).Scan(&gameVersion)
	if strings.TrimSpace(gameVersion) == "" {
		_ = conn.QueryRow(`
			SELECT COALESCE(game_version, '') FROM ingest_runs
			WHERE status = 'ok' AND source = 'scmdb' AND game_version IS NOT NULL AND game_version != ''
			ORDER BY id DESC LIMIT 1
		`).Scan(&gameVersion)
	}
	if strings.TrimSpace(gameVersion) == "" {
		_ = conn.QueryRow(`
			SELECT COALESCE(game_version, '') FROM ingest_runs
			WHERE status = 'ok' AND game_version IS NOT NULL AND game_version != ''
			ORDER BY id DESC LIMIT 1
		`).Scan(&gameVersion)
	}
	return strings.TrimSpace(gameVersion), entityCount, nil
}

func downloadAndExtractDB(client *http.Client, packageURL, outPath string, m *DBManifest) error {
	req, err := http.NewRequest(http.MethodGet, packageURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SC_Search-db-updater/1.0")
	ctx, cancel := context.WithTimeout(req.Context(), 5*time.Minute)
	defer cancel()
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("db update: download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("db update: download: HTTP %d", resp.StatusCode)
	}
	gzHash := sha256.New()
	limitedGz := io.LimitReader(resp.Body, maxDBPackageBytes+1)
	tee := io.TeeReader(limitedGz, gzHash)
	gzReader, err := gzip.NewReader(tee)
	if err != nil {
		return fmt.Errorf("db update: invalid gzip: %w", err)
	}
	defer gzReader.Close()

	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	rawHash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, rawHash), io.LimitReader(gzReader, maxDBRawBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("db update: decompress: %w", copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if n > maxDBRawBytes {
		return fmt.Errorf("db update: decompressed db exceeds %d bytes", maxDBRawBytes)
	}
	// Drain any trailing gzip bytes so gzHash covers the full archive.
	_, _ = io.Copy(io.Discard, tee)
	if got := hex.EncodeToString(gzHash.Sum(nil)); got != m.GzipSHA256 {
		return fmt.Errorf("db update: gzip sha256 mismatch (got %s want %s)", got, m.GzipSHA256)
	}
	if got := hex.EncodeToString(rawHash.Sum(nil)); got != m.RawSHA256 {
		return fmt.Errorf("db update: raw sha256 mismatch (got %s want %s)", got, m.RawSHA256)
	}
	return nil
}

func verifySQLiteSnapshot(dbPath string, wantEntities int) error {
	f, err := os.Open(dbPath)
	if err != nil {
		return err
	}
	hdr := make([]byte, len(sqliteMagicHeader))
	_, readErr := io.ReadFull(f, hdr)
	_ = f.Close()
	if readErr != nil || !bytes.Equal(hdr, sqliteMagicHeader) {
		return fmt.Errorf("db update: downloaded file is not a valid SQLite database")
	}
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM entities").Scan(&count); err != nil {
		return fmt.Errorf("db update: verify entities table: %w", err)
	}
	if wantEntities > 0 && count != wantEntities {
		return fmt.Errorf("db update: entity_count mismatch (manifest %d db %d)", wantEntities, count)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func fileSHA256AndSize(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func gzipFileAtomic(src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	mw := io.MultiWriter(out, h)
	gz, err := gzip.NewWriterLevel(mw, gzip.BestCompression)
	if err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if _, err := io.Copy(gz, in); err != nil {
		_ = gz.Close()
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := gz.Close(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	st, err := os.Stat(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), st.Size(), nil
}

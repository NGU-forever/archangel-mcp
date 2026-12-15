package overlay

import (
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makeTestSourceDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "src.sqlite")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stmts := []string{
		`CREATE TABLE entities (id INTEGER PRIMARY KEY, kind TEXT, canonical_name TEXT)`,
		`CREATE TABLE ingest_runs (id INTEGER PRIMARY KEY, source TEXT, status TEXT, game_version TEXT)`,
		`CREATE TABLE src_entities (id INTEGER PRIMARY KEY, raw TEXT)`,
		`INSERT INTO entities VALUES (1, 'ship', 'Anvil Carrack'), (2, 'commodity', 'Gold')`,
		`INSERT INTO ingest_runs VALUES (1, 'scmdb', 'ok', '4.10.3-live')`,
		`INSERT INTO src_entities VALUES (1, 'staging-only-payload')`,
	}
	for _, s := range stmts {
		if _, err := conn.Exec(s); err != nil {
			t.Fatalf("exec %s: %v", s, err)
		}
	}
	return path
}

func TestNormalizeDBManifestURL(t *testing.T) {
	t.Setenv("SC_SEARCH_DB_BASE_URL", "")
	t.Setenv("SC_SEARCH_DB_MANIFEST_URL", "")
	if got := NormalizeDBManifestURL(""); got != DefaultDBBaseURL+"/"+DBManifestFileName {
		t.Fatalf("empty -> %q", got)
	}
	if got := NormalizeDBManifestURL("https://mirror.example/sc/"); got != "https://mirror.example/sc/db_manifest.json" {
		t.Fatalf("dir -> %q", got)
	}
	if got := NormalizeDBManifestURL("https://mirror.example/sc/sc_knowledge.sqlite.gz"); got != "https://mirror.example/sc/db_manifest.json" {
		t.Fatalf("gz -> %q", got)
	}
	if got := NormalizeDBManifestURL("https://mirror.example/custom.json"); got != "https://mirror.example/custom.json" {
		t.Fatalf("json -> %q", got)
	}
}

func TestExportAndUpdateDBSnapshot(t *testing.T) {
	srcDB := makeTestSourceDB(t)
	outDir := filepath.Join(t.TempDir(), "dist")
	baseURL := "https://example.test/releases/download/data-latest"

	manifest, err := ExportDBSnapshot(srcDB, DBExportOptions{OutDir: outDir, BaseURL: baseURL})
	if err != nil {
		t.Fatalf("ExportDBSnapshot: %v", err)
	}
	if manifest.GameVersion != "4.10.3-live" || manifest.EntityCount != 2 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if manifest.URL != baseURL+"/"+DBPackageFileName {
		t.Fatalf("manifest.URL=%q", manifest.URL)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(outDir, DBManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	pkgBytes, err := os.ReadFile(filepath.Join(outDir, DBPackageFileName))
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case baseURL + "/" + DBManifestFileName:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(manifestBytes)), Header: http.Header{}}, nil
			case baseURL + "/" + DBPackageFileName:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(pkgBytes)), Header: http.Header{}}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: http.Header{}}, nil
			}
		}),
	}

	targetDir := t.TempDir()
	res, err := UpdateDB(DBUpdateOptions{ManifestURL: baseURL, DataDir: targetDir, Client: client})
	if err != nil {
		t.Fatalf("UpdateDB first: %v", err)
	}
	if res.Status != "updated" || res.EntityCount != 2 {
		t.Fatalf("first status=%+v", res)
	}

	// Verify src_entities was stripped in the installed DB.
	conn, err := sql.Open("sqlite", filepath.Join(targetDir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	var srcTables int
	if err := conn.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='src_entities'").Scan(&srcTables); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	conn.Close()
	if srcTables != 0 {
		t.Fatalf("expected src_entities stripped, found %d", srcTables)
	}

	// Second update with same manifest must short-circuit as up-to-date.
	res2, err := UpdateDB(DBUpdateOptions{ManifestURL: baseURL, DataDir: targetDir, Client: client})
	if err != nil {
		t.Fatalf("UpdateDB second: %v", err)
	}
	if res2.Status != "up-to-date" {
		t.Fatalf("second status=%q want up-to-date", res2.Status)
	}

	// Corrupted package must be rejected without touching the installed DB.
	badManifest := strings.Replace(string(manifestBytes), manifest.RawSHA256, strings.Repeat("a", 64), 1)
	badClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, DBManifestFileName) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(badManifest)), Header: http.Header{}}, nil
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(pkgBytes)), Header: http.Header{}}, nil
		}),
	}
	if _, err := UpdateDB(DBUpdateOptions{ManifestURL: baseURL, DataDir: targetDir, Client: badClient}); err == nil {
		t.Fatalf("expected sha256 mismatch error")
	}
	installedSHA, _, err := fileSHA256AndSize(filepath.Join(targetDir, DBFileName))
	if err != nil || installedSHA != manifest.RawSHA256 {
		t.Fatalf("existing DB was corrupted after failed update: sha=%q err=%v", installedSHA, err)
	}
}

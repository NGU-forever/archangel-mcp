package ingest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsePatchVersionAndSyncPatchNotesConsolidate(t *testing.T) {
	v1, ok1 := parsePatchVersion("Update:Star Citizen Alpha 4.10.3")
	v2, ok2 := parsePatchVersion("Update:Star Citizen Alpha 4.9.0")
	v3, ok3 := parsePatchVersion("Update:Star Citizen Alpha 5.0.0")
	if !ok1 || !ok2 || !ok3 || v1.minor <= v2.minor || v1.patch != 3 || v3.major != 5 {
		t.Fatalf("unexpected patch parse: %+v vs %+v vs %+v", v1, v2, v3)
	}

	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "p3.sqlite"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatalf("init: %v", err)
	}
	n, err := SyncPatchNotes(conn, []WikiDoc{
		{
			Title: "Update:Star Citizen Alpha 4.10.0",
			Body:  "Star Citizen Alpha 4.10.0 brings Siege of Orison and content instancing.",
			URL:   "https://starcitizen.tools/Update:Star_Citizen_Alpha_4.10.0",
		},
	}, nil)
	if err != nil {
		t.Fatalf("SyncPatchNotes: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 doc, got %d", n)
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: os.DevNull}); err != nil {
		t.Fatalf("Consolidate: %v", err)
	}
	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM documents_fts WHERE documents_fts MATCH 'Siege'`).Scan(&count); err != nil {
		t.Fatalf("fts query: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 FTS hit for Siege, got %d", count)
	}
}

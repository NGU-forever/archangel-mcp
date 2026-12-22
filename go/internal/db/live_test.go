package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func createVersionedDB(t *testing.T, path, version string) {
	t.Helper()
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`CREATE TABLE db_meta (key TEXT PRIMARY KEY, value TEXT); INSERT INTO db_meta VALUES ('active_game_version', ?)`, version); err != nil {
		t.Fatalf("seed %s: %v", path, err)
	}
}

func readActiveVersion(t *testing.T, conn *sql.DB) string {
	t.Helper()
	var ver string
	if err := conn.QueryRow(`SELECT value FROM db_meta WHERE key = 'active_game_version'`).Scan(&ver); err != nil {
		t.Fatalf("query version: %v", err)
	}
	return ver
}

func TestLiveDBAtomicRenameHotSwap(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sc_knowledge.sqlite")
	createVersionedDB(t, dbPath, "4.10.3")

	live, err := OpenLiveReadOnly(dbPath)
	if err != nil {
		t.Fatalf("OpenLiveReadOnly: %v", err)
	}
	defer live.Close()
	live.SetCheckInterval(0)

	var retiredCount atomic.Int32
	live.SetOnRetire(func(old *sql.DB) {
		retiredCount.Add(1)
	})

	// Hold an active lease on v1 while replacing the file via atomic os.Rename.
	conn1, release1 := live.Acquire()
	if got := readActiveVersion(t, conn1); got != "4.10.3" {
		t.Fatalf("initial version = %q, want 4.10.3", got)
	}

	tmpPath := filepath.Join(dir, "sc_knowledge.sqlite.tmp")
	createVersionedDB(t, tmpPath, "5.0.0")
	if err := os.Rename(tmpPath, dbPath); err != nil {
		t.Fatalf("atomic rename: %v", err)
	}

	// Next Acquire observes the new inode and returns v2 while v1 lease is still live.
	conn2, release2 := live.Acquire()
	if conn2 == conn1 {
		t.Fatalf("expected new *sql.DB after atomic rename")
	}
	if got := readActiveVersion(t, conn2); got != "5.0.0" {
		t.Fatalf("reloaded version = %q, want 5.0.0", got)
	}
	// Old connection must still be usable until its in-flight caller releases.
	if got := readActiveVersion(t, conn1); got != "4.10.3" {
		t.Fatalf("in-flight old conn version = %q, want 4.10.3", got)
	}
	if retiredCount.Load() != 0 {
		t.Fatalf("old conn retired while lease still held")
	}

	release1()
	if retiredCount.Load() != 1 {
		t.Fatalf("expected old conn to retire once last lease released, got %d", retiredCount.Load())
	}
	release2()
}

func TestLiveDBSurvivesCorruptReplacementAndConcurrentReads(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sc_knowledge.sqlite")
	createVersionedDB(t, dbPath, "5.0.0")

	live, err := OpenLiveReadOnly(dbPath)
	if err != nil {
		t.Fatalf("OpenLiveReadOnly: %v", err)
	}
	defer live.Close()
	live.SetCheckInterval(0)

	// Corrupt file replacement should fail probe and keep previous good DB.
	badPath := filepath.Join(dir, "bad.tmp")
	if err := os.WriteFile(badPath, []byte("not a sqlite file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(badPath, dbPath); err != nil {
		t.Fatal(err)
	}
	conn, release := live.Acquire()
	if got := readActiveVersion(t, conn); got != "5.0.0" {
		t.Fatalf("expected fallback to good DB 5.0.0, got %q", got)
	}
	release()

	// Concurrent readers during valid hot-swap must remain race-free.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				c, rel := live.Acquire()
				if c != nil {
					_ = readActiveVersion(t, c)
				}
				rel()
			}
		}()
	}
	goodPath := filepath.Join(dir, "good.tmp")
	createVersionedDB(t, goodPath, "5.1.0")
	if err := os.Rename(goodPath, dbPath); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	connFinal, relFinal := live.Acquire()
	defer relFinal()
	if got := readActiveVersion(t, connFinal); got != "5.1.0" {
		t.Fatalf("final version = %q, want 5.1.0", got)
	}
}

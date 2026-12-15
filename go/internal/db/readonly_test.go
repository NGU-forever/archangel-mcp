package db

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/frankxiong/sc-search/internal/repo"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func fixtureDBPath(t *testing.T) string {
	t.Helper()
	conn := testfixture.New(t)
	var path string
	if err := conn.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatalf("fixture path: %v", err)
	}
	return path
}

func TestOpenReadOnlyRejectsWritesOnChmodReadOnlyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only semantics differ on Windows")
	}
	path := fixtureDBPath(t)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	conn, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer conn.Close()

	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&n); err != nil {
		t.Fatalf("SELECT on read-only db: %v", err)
	}
	if _, err := conn.Exec(`CREATE TABLE ro_probe (id INTEGER PRIMARY KEY)`); err == nil {
		t.Fatal("CREATE TABLE must fail on read-only db")
	}
	if _, err := conn.Exec(`INSERT INTO entities (id) VALUES ('ro-probe')`); err == nil {
		t.Fatal("INSERT must fail on read-only db")
	}
}

func TestOpenReadOnlyConcurrentReads(t *testing.T) {
	path := fixtureDBPath(t)
	conn, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer conn.Close()
	if got := conn.Stats().MaxOpenConnections; got <= 1 {
		t.Fatalf("MaxOpenConnections=%d want > 1", got)
	}

	const workers = 8
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var n int
			if err := conn.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&n); err != nil {
				errs <- err
				return
			}
			if n == 0 {
				errs <- os.ErrNotExist
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read failed: %v", err)
	}
}

func TestOpenForReadResolvesSCSearchDB(t *testing.T) {
	path := fixtureDBPath(t)
	tmp := t.TempDir()
	t.Setenv("SC_SEARCH_CONFIG", filepath.Join(tmp, "config.json"))
	t.Setenv("SC_SEARCH_DB", path)

	conn, err := OpenForRead(tmp)
	if err != nil {
		t.Fatalf("OpenForRead: %v", err)
	}
	defer conn.Close()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("entities=%d err=%v", n, err)
	}
	if got := repo.ResolveDBPath(""); got != path {
		t.Fatalf("ResolveDBPath=%q want %q", got, path)
	}
}

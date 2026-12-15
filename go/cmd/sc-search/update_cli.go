package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/overlay"
	"github.com/frankxiong/sc-search/internal/repo"
)

// runUpdate implements `sc-search update`: manifest compare, SHA256 verify,
// gzip integrity check and atomic rename. Supports overlay (default), --db
// (full SQLite snapshot from GitHub Releases), or --all (both).
func runUpdate(args []string) error {
	manifestURL, dbURL, dataDir := "", "", ""
	updateDB, updateAll := false, false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--db":
			updateDB = true
		case args[i] == "--all":
			updateAll = true
		case args[i] == "--db-url":
			if i+1 >= len(args) {
				return fmt.Errorf("--db-url needs a value")
			}
			dbURL = args[i+1]
			updateDB = true
			i++
		case strings.HasPrefix(args[i], "--db-url="):
			dbURL = strings.TrimPrefix(args[i], "--db-url=")
			updateDB = true
		case args[i] == "--overlay-url" || args[i] == "--manifest-url":
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a value", args[i])
			}
			manifestURL = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--overlay-url="):
			manifestURL = strings.TrimPrefix(args[i], "--overlay-url=")
		case strings.HasPrefix(args[i], "--manifest-url="):
			manifestURL = strings.TrimPrefix(args[i], "--manifest-url=")
		case args[i] == "--data-dir":
			if i+1 >= len(args) {
				return fmt.Errorf("--data-dir needs a value")
			}
			dataDir = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--data-dir="):
			dataDir = strings.TrimPrefix(args[i], "--data-dir=")
		default:
			return fmt.Errorf("unknown update flag %q", args[i])
		}
	}
	if dataDir == "" {
		dataDir = resolveUpdateDataDir()
	}
	if updateAll {
		dbRes, err := overlay.UpdateDB(overlay.DBUpdateOptions{ManifestURL: dbURL, DataDir: dataDir})
		if err != nil {
			return err
		}
		ovRes, ovErr := overlay.Update(overlay.UpdateOptions{ManifestURL: manifestURL, DataDir: dataDir})
		out := map[string]any{"ok": ovErr == nil, "db": dbRes, "overlay": ovRes}
		if ovErr != nil {
			out["overlay_error"] = ovErr.Error()
		}
		payload, _ := json.Marshal(out)
		fmt.Println(string(payload))
		return ovErr
	}
	if updateDB {
		result, err := overlay.UpdateDB(overlay.DBUpdateOptions{ManifestURL: dbURL, DataDir: dataDir})
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		fmt.Println(string(payload))
		return nil
	}
	result, err := overlay.Update(overlay.UpdateOptions{ManifestURL: manifestURL, DataDir: dataDir})
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"ok": true, "result": result})
	fmt.Println(string(payload))
	return nil
}

func resolveUpdateDataDir() string {
	if dir := overlay.ResolveDataDir(); dir != "" {
		return dir
	}
	if bin, err := os.Executable(); err == nil {
		root := filepath.Dir(filepath.Dir(bin))
		if st, statErr := os.Stat(filepath.Join(root, "data")); statErr == nil && st.IsDir() {
			return filepath.Join(root, "data")
		}
	}
	if root, err := repo.FindRoot(""); err == nil {
		return filepath.Join(root, "data")
	}
	return ""
}

// runExportOverlay implements `sc-search ingest export-overlay`.
func runExportOverlay(dbPath string, args []string) error {
	outDir, baseURL := "dist/overlay", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--out" || args[i] == "-out":
			if i+1 >= len(args) {
				return fmt.Errorf("--out needs a value")
			}
			outDir = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--out="):
			outDir = strings.TrimPrefix(args[i], "--out=")
		case args[i] == "--base-url":
			if i+1 >= len(args) {
				return fmt.Errorf("--base-url needs a value")
			}
			baseURL = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--base-url="):
			baseURL = strings.TrimPrefix(args[i], "--base-url=")
		default:
			return fmt.Errorf("unknown export-overlay flag %q", args[i])
		}
	}
	conn, err := ingest.Open(dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := ingest.InitDB(conn); err != nil {
		return err
	}
	manifest, err := overlay.Export(conn, overlay.ExportOptions{OutDir: outDir, BaseURL: baseURL})
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"ok": true, "out": outDir, "manifest": manifest,
	})
	fmt.Println(string(payload))
	return nil
}

// runExportDB implements `sc-search ingest export-db`.
func runExportDB(dbPath string, args []string) error {
	outDir, baseURL := "dist/db", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--out" || args[i] == "-out":
			if i+1 >= len(args) {
				return fmt.Errorf("--out needs a value")
			}
			outDir = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--out="):
			outDir = strings.TrimPrefix(args[i], "--out=")
		case args[i] == "--base-url":
			if i+1 >= len(args) {
				return fmt.Errorf("--base-url needs a value")
			}
			baseURL = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--base-url="):
			baseURL = strings.TrimPrefix(args[i], "--base-url=")
		default:
			return fmt.Errorf("unknown export-db flag %q", args[i])
		}
	}
	manifest, err := overlay.ExportDBSnapshot(dbPath, overlay.DBExportOptions{
		OutDir: outDir, BaseURL: baseURL,
	})
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"ok": true, "out": outDir, "manifest": manifest,
	})
	fmt.Println(string(payload))
	return nil
}

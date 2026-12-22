package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/ingest"
	scmcp "github.com/frankxiong/sc-search/internal/mcp"
	"github.com/frankxiong/sc-search/internal/overlay"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/repo"
	"github.com/frankxiong/sc-search/internal/search"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "mcp":
		if err := runMCP(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search mcp: %v\n", err)
			os.Exit(1)
		}
	case "ingest":
		if err := runIngest(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search ingest: %v\n", err)
			os.Exit(1)
		}
	case "update":
		if err := runUpdate(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search update: %v\n", err)
			os.Exit(1)
		}
	case "remember":
		if err := runRemember(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search remember: %v\n", err)
			os.Exit(1)
		}
	case "mcp-config":
		// Hidden helper for setup_mcp: renders MCP configs with absolute paths.
		// No Python/Go toolchain needed on the user's machine.
		if len(os.Args) != 5 {
			fmt.Fprintf(os.Stderr, "usage: sc-search mcp-config <ROOT> <BIN> <DB>\n")
			os.Exit(2)
		}
		if err := renderMCPConfigs(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search mcp-config: %v\n", err)
			os.Exit(1)
		}
	case "install":
		if err := runInstall(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search install: %v\n", err)
			os.Exit(1)
		}
	case "doctor":
		if err := runDoctor(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "sc-search doctor: %v\n", err)
			os.Exit(1)
		}
	case "version", "--version", "-v":
		printVersion()
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "usage: sc-search <mcp|install|doctor|ingest|update|remember|mcp-config|version|help>\n")
	fmt.Fprintf(os.Stderr, "  mcp [--tools=orthogonal|memory]       start stdio MCP server (default: 6 orthogonal tools)\n")
	fmt.Fprintf(os.Stderr, "  install [--json] [--db PATH]   write ~/.config/sc-search/config.json + user entry\n")
	fmt.Fprintf(os.Stderr, "  doctor [--json]                five local environment checks\n")
	fmt.Fprintf(os.Stderr, "  ingest init            create/apply schema\n")
	fmt.Fprintf(os.Stderr, "  ingest status          show recent ingest_runs\n")
	fmt.Fprintf(os.Stderr, "  ingest sync aliases|wiki|patch-notes|localization|uex|scmdb|sccraft|scw|scw-items|scw-blueprints|sources|fast\n")
	fmt.Fprintf(os.Stderr, "  ingest consolidate [--report]  rebuild canonical entities + serving tables\n")
	fmt.Fprintf(os.Stderr, "  ingest export-overlay [--out dir] [--base-url URL]  build market_overlay.json.gz + manifest.json\n")
	fmt.Fprintf(os.Stderr, "  ingest export-db [--out dir] [--base-url URL]       build stripped sc_knowledge.sqlite.gz + db_manifest.json\n")
	fmt.Fprintf(os.Stderr, "  update [--db|--all] [--db-url URL] [--overlay-url URL] [--data-dir DIR]  atomically update overlay and/or full DB\n")
	fmt.Fprintf(os.Stderr, "  remember alias <alias> <target> [--kind ship] [--lang zh]\n")
	fmt.Fprintf(os.Stderr, "  remember tip <title> <content>  append a private TIPS.md section\n")
	fmt.Fprintf(os.Stderr, "  remember source <site> <url> [--domain loadout] [--note ...]  add a private trusted site\n")
}

// mcpToolMode resolves the MCP surface: CLI --tools wins over SC_MCP_TOOLS,
// which wins over the orthogonal default. Unknown values fall back inside
// mcp.NewServerWithMode.
func mcpToolMode(args []string) scmcp.ToolMode {
	mode := scmcp.ToolModeOrthogonal
	if env := strings.TrimSpace(os.Getenv("SC_MCP_TOOLS")); env != "" {
		mode = scmcp.ToolMode(strings.ToLower(env))
	}
	for _, arg := range args {
		if val, ok := strings.CutPrefix(arg, "--tools="); ok {
			mode = scmcp.ToolMode(strings.ToLower(strings.TrimSpace(val)))
		}
	}
	return mode
}

func runMCP(args []string) error {
	// MCP hosts only guarantee command+args+env; cwd is not part of the stdio
	// contract, so never require a repo root here. SC_SEARCH_DB is enough, and
	// a release zip still works with no env at all via its own directory.
	root, rootErr := repo.FindRoot("")
	if rootErr != nil {
		if bin, err := os.Executable(); err == nil {
			candidate := filepath.Dir(filepath.Dir(bin))
			if _, statErr := os.Stat(filepath.Join(candidate, "data", "sc_knowledge.sqlite")); statErr == nil {
				root = candidate
			}
		}
	}
	if root != "" {
		query.SetGuidesRoot(root)
	}
	liveDB, err := db.OpenLiveForRead(root)
	if err != nil {
		return fmt.Errorf("open DB: %w (set SC_SEARCH_DB to data/sc_knowledge.sqlite or run: sc-search ingest init)", err)
	}
	liveDB.SetOnRetire(func(old *sql.DB) {
		search.Invalidate(old)
		overlay.ResetCache()
	})
	defer liveDB.Close()
	go func() {
		conn, release := liveDB.Acquire()
		defer release()
		if conn != nil {
			_ = search.ForDB(conn)
			_ = overlay.Current(conn)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := scmcp.NewServerWithLiveDB(liveDB, mcpToolMode(args))
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func runIngest(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: sc-search ingest <init|status|sync>")
	}
	root, err := repo.FindRoot("")
	if err != nil {
		return err
	}
	path := ingest.DefaultDBPath(root)
	switch args[0] {
	case "init":
		conn, err := ingest.Open(path)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := ingest.InitDB(conn); err != nil {
			return err
		}
		fmt.Printf("initialized %s\n", path)
		return nil
	case "status":
		if _, err := os.Stat(path); err != nil {
			payload, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf("db missing: %s", path)})
			fmt.Println(string(payload))
			return fmt.Errorf("db missing")
		}
		conn, err := ingest.Open(path)
		if err != nil {
			return err
		}
		defer conn.Close()
		runs, err := ingest.RecentRuns(conn, 20)
		if err != nil {
			return err
		}
		payload, _ := json.MarshalIndent(map[string]any{"ok": true, "db": path, "runs": runs}, "", "  ")
		fmt.Println(string(payload))
		return nil
	case "consolidate":
		report := false
		for _, a := range args[1:] {
			if a == "--report" || a == "-report" {
				report = true
			}
		}
		conn, err := ingest.Open(path)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := ingest.InitDB(conn); err != nil {
			return err
		}
		opts := ingest.ConsolidateOptions{RepoRoot: root}
		if !report {
			opts.ReportPath = os.DevNull
		}
		res, err := ingest.Consolidate(conn, opts)
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{
			"ok": true, "source": "consolidate", "db": path, "result": res,
		})
		fmt.Println(string(payload))
		return nil
	case "export-overlay":
		return runExportOverlay(path, args[1:])
	case "export-db":
		return runExportDB(path, args[1:])
	case "sync":
		if len(args) < 2 {
			return fmt.Errorf("usage: sc-search ingest sync <aliases|wiki|patch-notes|localization|uex|scmdb|sccraft|scw|scw-items|scw-blueprints|sources|fast>")
		}
		conn, err := ingest.Open(path)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := ingest.InitDB(conn); err != nil {
			return err
		}
		switch args[1] {
		case "aliases":
			n, err := ingest.SyncAliases(conn, root, "")
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "aliases", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "wiki":
			n, err := ingest.SyncWikiLive(conn, nil, nil, 0)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "starcitizen_tools", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "patch-notes":
			n, err := ingest.SyncPatchNotes(conn, nil, nil)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "patch_notes", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "localization", "zh":
			n, err := ingest.SyncLocalization(conn, root, nil, nil)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "localization", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "uex":
			n, err := ingest.SyncUexLive(conn, root)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "uex", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "scmdb":
			channel := "live"
			version := ""
			if len(args) >= 3 {
				channel = args[2]
			}
			if len(args) >= 4 {
				version = args[3]
			}
			n, err := ingest.SyncScmdbLive(conn, root, channel, version)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "scmdb", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "scw":
			n, err := ingest.SyncScwVehicles(conn, nil)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "scw_api", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "scw-items":
			n, err := ingest.SyncScwItems(conn, nil)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "scw_items", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "sources":
			n, err := ingest.SyncSources(conn, root)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "sources", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		case "sccraft":
			channel := "live"
			version := ""
			doConsolidate := false
			pos := []string{}
			for _, a := range args[2:] {
				if a == "--consolidate" || a == "-consolidate" {
					doConsolidate = true
					continue
				}
				pos = append(pos, a)
			}
			if len(pos) >= 1 {
				channel = pos[0]
			}
			if len(pos) >= 2 {
				version = pos[1]
			}
			n, err := ingest.SyncSccraftLive(conn, root, channel, version)
			if err != nil {
				return err
			}
			out := map[string]any{
				"ok": true, "source": "sccraft", "row_count": n, "db": path,
			}
			if doConsolidate {
				res, cerr := ingest.Consolidate(conn, ingest.ConsolidateOptions{RepoRoot: root, ReportPath: os.DevNull})
				if cerr != nil {
					return cerr
				}
				out["consolidate"] = res
			}
			payload, _ := json.Marshal(out)
			fmt.Println(string(payload))
			return nil
		case "fast":
			channel := "live"
			if len(args) >= 3 && !strings.HasPrefix(args[2], "-") {
				channel = args[2]
			}
			bpCount, err := ingest.SyncSccraftLive(conn, root, channel, "")
			if err != nil {
				return fmt.Errorf("fast sync sccraft: %w", err)
			}
			out := map[string]any{
				"ok":           true,
				"source":       "fast",
				"db":           path,
				"sccraft_rows": bpCount,
			}
			if uexCount, uexErr := ingest.SyncUexLive(conn, root); uexErr != nil {
				out["uex_skipped"] = uexErr.Error()
			} else {
				out["uex_rows"] = uexCount
			}
			res, err := ingest.Consolidate(conn, ingest.ConsolidateOptions{RepoRoot: root, ReportPath: os.DevNull})
			if err != nil {
				return fmt.Errorf("fast sync consolidate: %w", err)
			}
			out["consolidate"] = res
			out["active_game_version"] = ingest.GetDBMeta(conn, "active_game_version")
			payload, _ := json.Marshal(out)
			fmt.Println(string(payload))
			return nil
		case "scw-blueprints":
			n, err := ingest.SyncScwBlueprints(conn, nil)
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"ok": true, "source": "scw_blueprint", "row_count": n, "db": path,
			})
			fmt.Println(string(payload))
			return nil
		default:
			return fmt.Errorf("unknown sync source %q", args[1])
		}
	default:
		return fmt.Errorf("unknown ingest subcommand %q", args[0])
	}
}

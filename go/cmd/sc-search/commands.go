package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/frankxiong/sc-search/internal/doctor"
	"github.com/frankxiong/sc-search/internal/repo"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

func runInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print a machine-readable report")
	root := fs.String("root", "", "release/repo root (default: auto-detect)")
	dbPath := fs.String("db", "", "knowledge SQLite path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	report, err := doctor.Install(doctor.InstallOptions{
		Root: firstRoot(*root), DBPath: *dbPath,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(report)
	}
	fmt.Printf("已写入全局配置: %s\n", report.ConfigPath)
	fmt.Printf("  bin_path = %s\n  db_path  = %s\n", report.BinPath, report.DBPath)
	if report.TipsPath != "" {
		fmt.Printf("  tips_path = %s\n", report.TipsPath)
	}
	if report.UserAliasesPath != "" {
		fmt.Printf("  user_aliases_path = %s\n", report.UserAliasesPath)
	}
	if report.SymlinkPath != "" {
		if report.SymlinkCreated {
			fmt.Printf("已注册用户级入口: %s\n", report.SymlinkPath)
		} else {
			fmt.Printf("用户级入口已存在: %s\n", report.SymlinkPath)
		}
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	if report.PathHint != "" {
		fmt.Printf("PATH 提示: %s\n", report.PathHint)
	}
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print machine-readable JSON")
	root := fs.String("root", "", "release/repo root (default: auto-detect)")
	dbPath := fs.String("db", "", "knowledge SQLite path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	report := doctor.Run(context.Background(), doctor.Options{
		Root: firstRoot(*root), DBPath: *dbPath,
	})
	if *asJSON {
		if err := printJSON(report); err != nil {
			return err
		}
	} else {
		doctor.Print(report)
	}
	if !report.OK {
		return fmt.Errorf("doctor found FAIL checks")
	}
	return nil
}

func printVersion() {
	fmt.Printf("sc-search %s (%s/%s)\n", scversion.Version, runtime.GOOS, runtime.GOARCH)
}

func printJSON(payload any) error {
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func firstRoot(explicit string) string {
	if root := strings.TrimSpace(explicit); root != "" {
		return root
	}
	if root, err := repo.FindRoot(""); err == nil {
		return root
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(filepath.Dir(exe))
	}
	return ""
}

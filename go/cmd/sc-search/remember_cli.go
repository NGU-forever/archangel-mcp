package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/repo"
)

func runRemember(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: sc-search remember <alias|tip|source> ...")
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "alias":
		return runRememberAlias(args[1:])
	case "tip":
		return runRememberTip(args[1:])
	case "source":
		return runRememberSource(args[1:])
	default:
		return fmt.Errorf("unknown remember mode %q (want alias|tip|source)", args[0])
	}
}

func runRememberAlias(args []string) error {
	positional := []string{}
	kind, lang := "ship", "zh"
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--kind":
			if i+1 >= len(args) {
				return fmt.Errorf("--kind needs a value")
			}
			kind = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--kind="):
			kind = strings.TrimPrefix(args[i], "--kind=")
		case args[i] == "--lang":
			if i+1 >= len(args) {
				return fmt.Errorf("--lang needs a value")
			}
			lang = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--lang="):
			lang = strings.TrimPrefix(args[i], "--lang=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown remember alias flag %q", args[i])
		default:
			positional = append(positional, args[i])
		}
	}
	if len(positional) != 2 {
		return fmt.Errorf("usage: sc-search remember alias <alias> <target> [--kind ship] [--lang zh]")
	}
	root, err := resolveCLIRoot()
	if err != nil && strings.TrimSpace(os.Getenv("SC_SEARCH_DB")) == "" {
		return err
	}
	conn, err := db.Open(root)
	if err != nil {
		return err
	}
	defer conn.Close()
	entry, err := memory.RememberAlias(memory.DBValidator(conn), positional[0], positional[1], kind, lang)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"ok": true, "alias": entry, "path": memory.ResolveUserAliasesPath(),
	})
	fmt.Println(string(payload))
	return nil
}

// resolveCLIRoot supports both a dev checkout and a Release zip whose CWD is
// arbitrary: SC_SEARCH_DB still wins inside db.Open.
func resolveCLIRoot() (string, error) {
	root, err := repo.FindRoot("")
	if err == nil {
		return root, nil
	}
	if bin, binErr := os.Executable(); binErr == nil {
		candidate := filepath.Dir(filepath.Dir(bin))
		if _, statErr := os.Stat(filepath.Join(candidate, "data", "sc_knowledge.sqlite")); statErr == nil {
			return candidate, nil
		}
	}
	return "", err
}

func runRememberTip(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: sc-search remember tip <title> <content>")
	}
	title := strings.TrimSpace(args[0])
	body := strings.Join(args[1:], " ")
	path, err := memory.AppendTip(title, body)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"ok": true, "mode": "tip", "title": title, "path": path})
	fmt.Println(string(payload))
	return nil
}

func runRememberSource(args []string) error {
	positional := []string{}
	domain, note := "general", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--domain":
			if i+1 >= len(args) {
				return fmt.Errorf("--domain needs a value")
			}
			domain = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--domain="):
			domain = strings.TrimPrefix(args[i], "--domain=")
		case args[i] == "--note":
			if i+1 >= len(args) {
				return fmt.Errorf("--note needs a value")
			}
			note = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--note="):
			note = strings.TrimPrefix(args[i], "--note=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown remember source flag %q", args[i])
		default:
			positional = append(positional, args[i])
		}
	}
	if len(positional) < 2 {
		return fmt.Errorf("usage: sc-search remember source <site_name> <url> [--domain loadout] [--note ...]")
	}
	entry, err := memory.AppendSource(positional[0], positional[1], domain, note)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"ok": true, "mode": "source", "source": entry, "path": memory.ResolveUserSourcesPath(),
	})
	fmt.Println(string(payload))
	return nil
}

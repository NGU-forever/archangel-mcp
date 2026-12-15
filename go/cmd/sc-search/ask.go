package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/orchestrate"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/repo"
)

type askFlags struct {
	dbPath  string
	detail  string
	trace   string
	primary string
	json    bool
	jsonl   bool
}

// runAsk is the batch-friendly primitive used by tools/offline/eval_runner.py.
// It is intentionally not part of the default MCP surface.
func runAsk(args []string) error {
	flags, question, err := parseAskArgs(args)
	if err != nil {
		return err
	}
	conn, root, err := openAskDB(flags.dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	if root != "" {
		query.SetGuidesRoot(root)
	}
	engine := orchestrate.NewEngine(conn)
	if flags.jsonl {
		return runAskJSONL(engine, flags)
	}
	res := askOne(engine, question, flags.primary, flags)
	return writeAskResult(res, question, flags.json)
}

func parseAskArgs(args []string) (askFlags, string, error) {
	flags := askFlags{detail: "brief", trace: "none"}
	pos := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		next := func() (string, bool) {
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		switch {
		case arg == "--json":
			flags.json = true
		case arg == "--jsonl":
			flags.jsonl = true
		case arg == "--db":
			value, ok := next()
			if !ok {
				return flags, "", errors.New("--db needs a value")
			}
			flags.dbPath = value
		case strings.HasPrefix(arg, "--db="):
			flags.dbPath = strings.TrimPrefix(arg, "--db=")
		case arg == "--detail":
			value, ok := next()
			if !ok {
				return flags, "", errors.New("--detail needs a value")
			}
			flags.detail = value
		case arg == "--trace":
			value, ok := next()
			if !ok {
				return flags, "", errors.New("--trace needs a value")
			}
			flags.trace = value
		case arg == "--primary":
			value, ok := next()
			if !ok {
				return flags, "", errors.New("--primary needs a value")
			}
			flags.primary = value
		case strings.HasPrefix(arg, "--primary="):
			flags.primary = strings.TrimPrefix(arg, "--primary=")
		case arg == "--help" || arg == "-h":
			return flags, "", errors.New("usage: sc-search ask [--db PATH] [--json|--jsonl] [--detail brief|full] [--trace none|compact|full] [--primary X] <question>")
		default:
			pos = append(pos, arg)
		}
	}
	if flags.jsonl {
		return flags, "", nil
	}
	question := strings.TrimSpace(strings.Join(pos, " "))
	if question == "" {
		return flags, "", errors.New("question is required")
	}
	return flags, question, nil
}

func openAskDB(path string) (*sql.DB, string, error) {
	if path == "" {
		path = os.Getenv("SC_SEARCH_DB")
	}
	root, rootErr := repo.FindRoot("")
	if path == "" {
		if rootErr != nil {
			return nil, "", fmt.Errorf("database path not found (set --db or SC_SEARCH_DB): %w", rootErr)
		}
		path = root + "/data/sc_knowledge.sqlite"
	}
	_ = os.Setenv("SC_SEARCH_DB", path)
	conn, err := db.OpenForRead(root)
	if err != nil {
		return nil, root, err
	}
	return conn, root, nil
}

func runAskJSONL(engine *orchestrate.Engine, flags askFlags) error {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	writer := bufio.NewWriter(os.Stdout)
	defer writer.Flush()
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		question, primary := line, flags.primary
		var payload map[string]any
		if json.Unmarshal([]byte(line), &payload) == nil {
			if q, ok := payload["question"].(string); ok {
				question = q
			}
			if p, ok := payload["primary"].(string); ok && p != "" {
				primary = p
			}
		}
		res := askOne(engine, question, primary, flags)
		body, err := askJSON(res, question)
		if err != nil {
			return err
		}
		if _, err := writer.WriteString(body + "\n"); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func askOne(engine *orchestrate.Engine, question, primary string, flags askFlags) orchestrate.AskResult {
	started := time.Now()
	res := engine.Ask(context.Background(), orchestrate.AskInput{
		Question:    question,
		Primary:     primary,
		DetailLevel: flags.detail,
		TraceLevel:  flags.trace,
	})
	setElapsed(res.Meta, time.Since(started))
	return res
}

func askJSON(res orchestrate.AskResult, question string) (string, error) {
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", err
	}
	body["question"] = question
	body["elapsed_ms"] = 0.0
	if meta, ok := body["meta"].(map[string]any); ok {
		if value, ok := meta["elapsed_ms"].(float64); ok {
			body["elapsed_ms"] = value
		}
	}
	merged, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	return string(merged), nil
}

func setElapsed(meta map[string]any, elapsed time.Duration) {
	if meta == nil {
		return
	}
	meta["elapsed_ms"] = float64(elapsed.Microseconds()) / 1000.0
}

func writeAskResult(res orchestrate.AskResult, question string, asJSON bool) error {
	if !asJSON {
		fmt.Println(res.AnswerDraft)
		return nil
	}
	body, err := askJSON(res, question)
	if err != nil {
		return err
	}
	fmt.Println(body)
	return nil
}

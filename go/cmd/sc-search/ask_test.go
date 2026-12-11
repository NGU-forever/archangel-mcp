package main

import (
	"encoding/json"
	"testing"

	"github.com/frankxiong/sc-search/internal/orchestrate"
)

func TestParseAskArgsJSONLBatch(t *testing.T) {
	flags, question, err := parseAskArgs([]string{"--jsonl", "--db", "/tmp/x.sqlite", "--trace", "none"})
	if err != nil {
		t.Fatal(err)
	}
	if !flags.jsonl || flags.dbPath != "/tmp/x.sqlite" || question != "" {
		t.Fatalf("unexpected flags=%+v question=%q", flags, question)
	}
}

func TestAskJSONCarriesQuestionAndElapsed(t *testing.T) {
	res := orchestrate.AskResult{
		OK: true, Status: "completed",
		Meta: map[string]any{"elapsed_ms": 12.5},
	}
	body, err := askJSON(res, "卡拉克货舱多大")
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["question"] != "卡拉克货舱多大" {
		t.Fatalf("question=%v", parsed["question"])
	}
	if parsed["elapsed_ms"] != 12.5 {
		t.Fatalf("elapsed_ms=%v", parsed["elapsed_ms"])
	}
	if parsed["status"] != "completed" {
		t.Fatalf("status=%v", parsed["status"])
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/ingest"
)

func TestResourcesListReadAndTemplates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SC_SEARCH_CONFIG_DIR", dir)
	conn, err := ingest.Open(filepath.Join(dir, "res.sqlite"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if err := ingest.InitDB(conn); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := ingest.SyncPatchNotes(conn, []ingest.WikiDoc{
		{
			Title: "Update:Star Citizen Alpha 5.0.0",
			Body:  "Star Citizen Alpha 5.0.0 introduces major engineering and base building gameplay.",
			URL:   "https://starcitizen.tools/Update:Star_Citizen_Alpha_5.0.0",
		},
	}, nil); err != nil {
		t.Fatalf("SyncPatchNotes: %v", err)
	}

	session := connectSession(t, NewServer(conn))
	ctx := context.Background()

	listRes, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if len(listRes.Resources) != 5 {
		t.Fatalf("expected 5 static resources, got %d", len(listRes.Resources))
	}

	tmplRes, err := session.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	if len(tmplRes.ResourceTemplates) != 2 {
		t.Fatalf("expected 2 resource templates, got %d", len(tmplRes.ResourceTemplates))
	}

	// 1. sc://meta/status returns valid JSON with counts.
	metaRes, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriMetaStatus})
	if err != nil || len(metaRes.Contents) == 0 {
		t.Fatalf("read meta status: err=%v len=%d", err, len(metaRes.Contents))
	}
	var statusObj map[string]any
	if err := json.Unmarshal([]byte(metaRes.Contents[0].Text), &statusObj); err != nil {
		t.Fatalf("meta status invalid JSON: %v", err)
	}
	if statusObj["db_open"] != true {
		t.Fatalf("expected db_open=true, got %v", statusObj["db_open"])
	}

	// 2. sc://mechanics/index and sc://mechanics/mining_and_crafting.
	idxRes, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriMechanicsIndex})
	if err != nil || !strings.Contains(idxRes.Contents[0].Text, "mining_and_crafting") {
		t.Fatalf("read mechanics index: err=%v", err)
	}
	cardRes, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "sc://mechanics/mining_and_crafting"})
	if err != nil || !strings.Contains(cardRes.Contents[0].Text, "RS") {
		t.Fatalf("read mechanics card: err=%v", err)
	}

	// 3. sc://patch-notes/latest and sc://patch-notes/5.0.0.
	pnLatest, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriPatchNotesLatest})
	if err != nil || !strings.Contains(pnLatest.Contents[0].Text, "Alpha 5.0.0") {
		t.Fatalf("read latest patch notes: err=%v", err)
	}
	pnVer, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "sc://patch-notes/5.0.0"})
	if err != nil || !strings.Contains(pnVer.Contents[0].Text, "engineering") {
		t.Fatalf("read 5.0.0 patch notes: err=%v", err)
	}

	// 4. Missing private memory files degrade gracefully.
	tipsRes, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriMemoryTips})
	if err != nil || len(tipsRes.Contents) == 0 {
		t.Fatalf("read private tips fallback: err=%v", err)
	}
	srcRes, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriMemorySources})
	if err != nil || len(srcRes.Contents) == 0 {
		t.Fatalf("read private sources fallback: err=%v", err)
	}

	// 5. Unknown mechanics topic returns not-found error.
	if _, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "sc://mechanics/nonexistent_topic"}); err == nil {
		t.Fatalf("expected error for unknown mechanics topic")
	}
}

func TestPromptsListAndGetWorkflows(t *testing.T) {
	session := connectSession(t, NewServer(nil))
	ctx := context.Background()

	listRes, err := session.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	if len(listRes.Prompts) != 5 {
		t.Fatalf("expected 5 prompts, got %d", len(listRes.Prompts))
	}

	// ship_loadout with arguments.
	res, err := session.GetPrompt(ctx, &sdk.GetPromptParams{
		Name:      "ship_loadout",
		Arguments: map[string]string{"ship": "Cutlass Black", "role": "PvE"},
	})
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("GetPrompt ship_loadout: err=%v len=%d", err, len(res.Messages))
	}
	txt := res.Messages[0].Content.(*sdk.TextContent).Text
	if !strings.Contains(txt, "Cutlass Black") || !strings.Contains(txt, "hardpoints_json") || !strings.Contains(txt, "ship_loadout") {
		t.Fatalf("unexpected ship_loadout prompt text: %s", txt)
	}

	// mining_plan with defaults.
	mRes, err := session.GetPrompt(ctx, &sdk.GetPromptParams{Name: "mining_plan"})
	if err != nil || len(mRes.Messages) != 1 {
		t.Fatalf("GetPrompt mining_plan: err=%v", err)
	}
	if !strings.Contains(mRes.Messages[0].Content.(*sdk.TextContent).Text, "Prospector") {
		t.Fatalf("expected default Prospector in mining_plan")
	}

	// Missing required arg returns error.
	if _, err := session.GetPrompt(ctx, &sdk.GetPromptParams{Name: "ship_buy_advisor"}); err == nil {
		t.Fatalf("expected error when budget_auec is missing")
	}

	// patch_brief works even when db is nil.
	pRes, err := session.GetPrompt(ctx, &sdk.GetPromptParams{Name: "patch_brief"})
	if err != nil || len(pRes.Messages) != 1 {
		t.Fatalf("GetPrompt patch_brief: err=%v", err)
	}
}

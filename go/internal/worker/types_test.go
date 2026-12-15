package worker

import (
	"reflect"
	"testing"
)

func TestCallResultMapRoundTrip(t *testing.T) {
	zero := 0
	one := 1
	cases := []struct {
		name string
		row  CallResult
	}{
		{
			name: "ok result",
			row: CallResult{
				ID: "c1", Tool: "sc_best_prices",
				Args: map[string]any{"commodity": "Gold"},
				OK:   true,
				Data: map[string]any{"prices": []any{}},
				Meta: map[string]any{"stale": false},
			},
		},
		{
			name: "skipped upstream failure",
			row: CallResult{
				ID: "c2", Tool: "sc_entity_facts",
				Args:    map[string]any{"name_or_id": "$r1.canonical"},
				OK:      false,
				Skipped: true,
				Error:   "upstream_failed",
				Data:    nil,
				Meta:    map[string]any{"why": "upstream_failed", "failed_need": "r1"},
			},
		},
		{
			name: "augmented zero evidence weight and nil meta",
			row: CallResult{
				ID: "aug_empty_sc_answer", Tool: "sc_answer",
				Args:           map[string]any{"question": "howto"},
				OK:             true,
				Data:           map[string]any{"answer_draft": "x"},
				Augmented:      true,
				EvidenceWeight: &zero,
			},
		},
		{
			name: "augmented positive evidence weight",
			row: CallResult{
				ID: "aug_facts_r1", Tool: "sc_entity_facts",
				Args:           map[string]any{"name_or_id": "Carrack"},
				OK:             true,
				Data:           map[string]any{"entity": "Carrack"},
				Meta:           map[string]any{},
				Augmented:      true,
				EvidenceWeight: &one,
			},
		},
		{
			name: "nil args and nil meta",
			row:  CallResult{ID: "x", Tool: "sc_locations"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.row.ToMap()
			got := CallResultFromMap(m)
			if !reflect.DeepEqual(got, tc.row) {
				t.Fatalf("round trip mismatch:\n got %#v\nwant %#v", got, tc.row)
			}
			if again := got.ToMap(); !reflect.DeepEqual(again, m) {
				t.Fatalf("ToMap not stable:\n got %#v\nwant %#v", again, m)
			}
		})
	}
}

func TestCallResultToMapOptionalFields(t *testing.T) {
	zero := 0
	base := CallResult{
		ID: "c1", Tool: "sc_best_prices",
		Args: map[string]any{}, OK: true, Meta: map[string]any{},
	}
	m := base.ToMap()
	for _, key := range []string{"skipped", "augmented", "evidence_weight"} {
		if _, ok := m[key]; ok {
			t.Fatalf("%s must be omitted by default: %#v", key, m)
		}
	}
	skipped := base
	skipped.Skipped = true
	skipped.Augmented = true
	skipped.EvidenceWeight = &zero
	m = skipped.ToMap()
	if m["skipped"] != true || m["augmented"] != true || m["evidence_weight"] != 0 {
		t.Fatalf("optional fields not preserved: %#v", m)
	}
}

func TestCallResultFromMapJSONShape(t *testing.T) {
	got := CallResultFromMap(map[string]any{
		"id": "aug", "tool": "sc_answer",
		"args":            map[string]any{"question": "x"},
		"ok":              true,
		"skipped":         true,
		"augmented":       true,
		"error":           nil,
		"data":            map[string]any{"answer_draft": "x"},
		"meta":            map[string]any{"why": "no_match"},
		"evidence_weight": float64(0),
	})
	if !got.OK || !got.Skipped || !got.Augmented {
		t.Fatalf("unexpected conversion: %#v", got)
	}
	if got.EvidenceWeight == nil || *got.EvidenceWeight != 0 {
		t.Fatalf("evidence_weight=%v, want 0", got.EvidenceWeight)
	}
	if got.Meta["why"] != "no_match" {
		t.Fatalf("meta=%#v", got.Meta)
	}
}

func TestTypedHelpersIgnoreSkippedRows(t *testing.T) {
	zero := 0
	rows := []CallResult{
		{
			ID: "skip", Tool: "sc_entity_facts", Skipped: true, Error: "upstream_failed",
			Meta: map[string]any{"why": "upstream_failed", "stale": true, "source": "uex"},
		},
		{
			ID: "bad", Tool: "sc_best_prices", Args: map[string]any{"commodity": "Gold"},
			Error: "boom", Meta: map[string]any{},
		},
		{
			ID: "weak", Tool: "sc_answer", OK: true,
			Data: map[string]any{"answer_draft": "x"}, Meta: map[string]any{},
			Augmented: true, EvidenceWeight: &zero,
		},
	}
	failed := CollectFailedCallsTyped(rows)
	if len(failed) != 1 || failed[0]["tool"] != "sc_best_prices" {
		t.Fatalf("failed=%#v, want only the real sc_best_prices failure", failed)
	}
	meta := AggregateCallMetaTyped(rows)
	if meta["stale"] != false {
		t.Fatalf("stale=%v, want false (skipped row must be ignored)", meta["stale"])
	}
	sources := map[string]bool{}
	for _, s := range meta["sources"].([]any) {
		if str, ok := s.(string); ok {
			sources[str] = true
		}
	}
	if sources["sc_entity_facts"] {
		t.Fatalf("sources=%#v must not include skipped tool", meta["sources"])
	}
	if !sources["sc_best_prices"] || !sources["sc_answer"] {
		t.Fatalf("sources=%#v missing real calls", meta["sources"])
	}
	if present := familiesPresentTyped(rows); len(present) != 0 {
		t.Fatalf("zero-weight and failed rows must not populate families: %#v", present)
	}
}

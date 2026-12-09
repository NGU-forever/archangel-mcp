package ingest

import (
	"strings"
	"testing"
)

func TestScmdbExtraFieldsIngested(t *testing.T) {
	conn := openTestDB(t)
	payload := map[string]any{
		"version": "4.10.3-live.extra",
		"resourcePools": map[string]any{
			"r1": map[string]any{"name": "WiDoW"},
		},
		"shipPools": map[string]any{
			"sp1": []any{"Aegis Vanguard Sentinel"},
		},
		"cargoManifestPools": map[string]any{
			"cm1": map[string]any{"resources": []any{map[string]any{"name": "WiDoW", "prob": 1.0}}},
		},
		"scopes": map[string]any{
			"sg1": map[string]any{
				"displayName": "Standing",
				"ranks": []any{
					map[string]any{"name": "Neutral", "minReputation": 0.0},
					map[string]any{"name": "Junior", "minReputation": 500.0},
				},
			},
		},
		"factionRewardsPools": []any{
			[]any{map[string]any{"amount": 50.0, "factionGuid": "f1", "scopeGuid": "sg1"}},
		},
		"pyroRegions": map[string]any{
			"A": map[string]any{
				"locations": []any{
					map[string]any{"guid": "p1", "name": "Pyro", "navIcon": "Star"},
					map[string]any{"guid": "p2", "name": "Pyro I", "navIcon": "Planet"},
				},
			},
		},
		"regions": map[string]any{
			"Stanton": map[string]any{
				"name": "Stanton",
				"locations": []any{
					map[string]any{"guid": "g1", "name": "Stanton", "navIcon": "Star"},
					map[string]any{"guid": "g2", "name": "Hurston", "navIcon": "Planet"},
				},
			},
		},
		"contracts": []any{
			map[string]any{
				"id": "m-extra", "debugName": "Extra_Mission", "title": "Extra Mission",
				"contractorName": "Testers", "rewardUEC": 5000.0,
				"description":         "Deliver the thing.",
				"factionRewardsIndex": 0.0,
				"canBeShared":         true, "onceOnly": false,
				"canReacceptAfterAbandoning": true, "canReacceptAfterFailing": false,
				"haulingOrders": []any{
					map[string]any{"resource": "r1", "minSCU": 1.0, "maxSCU": 4.0},
				},
				"prerequisites": map[string]any{
					"location": []any{map[string]any{"name": "Stanton"}},
				},
				"shipEncounters": map[string]any{
					"spawnConfig": map[string]any{
						"groups": []any{
							map[string]any{
								"role": "Target", "poolId": "sp1",
								"waves": []any{map[string]any{"name": "Target", "slots": []any{
									map[string]any{"poolId": "sp1", "cargoManifest": "cm1"},
								}}},
							},
						},
					},
				},
			},
		},
	}
	if _, err := SyncScmdbPayload(conn, payload); err != nil {
		t.Fatal(err)
	}
	fact := func(key string) string {
		var v string
		if err := conn.QueryRow("SELECT value_text FROM facts WHERE key = ? AND source = 'scmdb'", key).Scan(&v); err != nil {
			t.Fatalf("fact %s: %v", key, err)
		}
		return v
	}
	if fact("can_be_shared") != "1" || fact("once_only") != "0" {
		t.Fatalf("share flags wrong: %q %q", fact("can_be_shared"), fact("once_only"))
	}
	if fact("can_reaccept_after_abandoning") != "1" || fact("can_reaccept_after_failing") != "0" {
		t.Fatalf("reaccept flags wrong")
	}
	if !strings.Contains(fact("hauling_orders_json"), "WiDoW") {
		t.Fatalf("hauling json=%s", fact("hauling_orders_json"))
	}
	if !strings.Contains(fact("prerequisites_json"), "Stanton") {
		t.Fatalf("prereq json=%s", fact("prerequisites_json"))
	}
	if fact("description") != "Deliver the thing." {
		t.Fatalf("description=%q", fact("description"))
	}
	if n := scalarInt(t, conn, `
		SELECT COUNT(*) FROM relations r JOIN entities t ON t.id = r.to_id
		WHERE r.rel_type = 'mission_cargo' AND t.canonical_name = 'WiDoW' AND r.qty = 4
	`); n != 1 {
		t.Fatalf("mission_cargo rows=%d", n)
	}
	if n := scalarInt(t, conn, `
		SELECT COUNT(*) FROM relations r JOIN entities t ON t.id = r.to_id
		WHERE r.rel_type = 'mission_spawns_ship' AND t.canonical_name = 'Aegis Vanguard Sentinel'
	`); n != 1 {
		t.Fatalf("mission_spawns_ship rows=%d", n)
	}
	if n := scalarInt(t, conn, `
		SELECT COUNT(*) FROM relations r JOIN entities t ON t.id = r.to_id
		WHERE r.rel_type = 'mission_spawns_cargo' AND t.canonical_name = 'WiDoW'
	`); n != 1 {
		t.Fatalf("mission_spawns_cargo rows=%d", n)
	}
	if !strings.Contains(fact("cargo_manifests_json"), "cm1") {
		t.Fatalf("cargo_manifests_json=%s", fact("cargo_manifests_json"))
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM entities WHERE kind = 'scope' AND canonical_name = 'Standing'"); n != 1 {
		t.Fatalf("scope entity=%d", n)
	}
	var ranks string
	if err := conn.QueryRow("SELECT value_text FROM facts WHERE key = 'ranks_json'").Scan(&ranks); err != nil || !strings.Contains(ranks, "Junior") {
		t.Fatalf("ranks=%q err=%v", ranks, err)
	}
	if n := scalarInt(t, conn, `
		SELECT COUNT(*) FROM relations r JOIN entities t ON t.id = r.to_id
		WHERE r.rel_type = 'mission_rep_reward' AND t.canonical_name = 'Standing' AND r.qty = 50
	`); n != 1 {
		t.Fatalf("mission_rep_reward rows=%d", n)
	}
	var total float64
	if err := conn.QueryRow("SELECT value_num FROM facts WHERE key = 'rep_reward_total'").Scan(&total); err != nil || total != 50 {
		t.Fatalf("rep_reward_total=%v err=%v", total, err)
	}
	var pyroI int64
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'location' AND canonical_name = 'Pyro I'").Scan(&pyroI); err != nil {
		t.Fatal(err)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM relations WHERE from_id = ? AND rel_type = 'located_in'", pyroI); n != 1 {
		t.Fatalf("pyro located_in rows=%d", n)
	}
	var hurstonID int64
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'location' AND canonical_name = 'Hurston'").Scan(&hurstonID); err != nil {
		t.Fatal(err)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM relations WHERE from_id = ? AND rel_type = 'located_in'", hurstonID); n != 1 {
		t.Fatalf("located_in rows=%d", n)
	}
}

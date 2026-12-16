package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUexP2RentalsItemPricesRefineriesAndShipPorts(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "p2.sqlite"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatalf("init: %v", err)
	}

	// 1. Sync a ship with ports + an item so UEX P2 can attach prices to them.
	if _, err := SyncScwVehicles(conn, []map[string]any{
		{
			"uuid":      "ship-cutlass-1",
			"name":      "Cutlass Black",
			"game_name": "Cutlass Black",
			"slug":      "cutlass-black",
			"ports": []any{
				map[string]any{"type": "Shield", "sizes": map[string]any{"min": 2, "max": 2}},
				map[string]any{"type": "QuantumDrive", "sizes": map[string]any{"min": 2, "max": 2}},
				map[string]any{"type": "WeaponGun", "sizes": map[string]any{"min": 1, "max": 3}},
				map[string]any{"type": "WeaponGun", "sizes": map[string]any{"min": 1, "max": 3}},
			},
		},
	}); err != nil {
		t.Fatalf("SyncScwVehicles: %v", err)
	}
	if _, err := SyncScwItems(conn, []map[string]any{
		{
			"uuid":    "fr76-uuid-1",
			"slug":    "fr-76",
			"name":    "FR-76",
			"type":    "Shield",
			"size":    float64(2),
			"grade":   "A",
			"class":   "Military",
			"version": "4.10.3-LIVE",
		},
	}); err != nil {
		t.Fatalf("SyncScwItems: %v", err)
	}

	// 2. Sync UEX P2 payload: rentals + item prices + refinery yields + methods.
	payload := UexPayload{
		GameVersion: "4.10.3",
		Terminals: []map[string]any{
			{"id": 10, "name": "Vantage Rentals Lorville", "star_system_name": "Stanton"},
			{"id": 11, "name": "CenterMass Area 18", "star_system_name": "Stanton"},
			{"id": 12, "name": "CRU-L1 Refinery", "star_system_name": "Stanton"},
		},
		Commodities: []map[string]any{
			{"id": 45, "name": "Quantanium"},
		},
		Vehicles: []map[string]any{
			{"id": 100, "name": "Cutlass Black", "name_full": "Cutlass Black"},
		},
		VehicleRentals: []map[string]any{
			{"id_vehicle": 100, "id_terminal": 10, "price_rent": 42000, "vehicle_name": "Cutlass Black", "terminal_name": "Vantage Rentals Lorville"},
		},
		ItemPrices: []map[string]any{
			{"id_terminal": 11, "price_buy": 81000, "item_name": "FR-76", "item_uuid": "fr76-uuid-1", "terminal_name": "CenterMass Area 18"},
			{"id_terminal": 11, "price_buy": 500, "item_name": "Unrelated Hat", "item_uuid": "hat-uuid", "terminal_name": "CenterMass Area 18"},
		},
		RefineryYields: []map[string]any{
			{"id_terminal": 12, "commodity_name": "Quantanium (Ore)", "space_station_name": "CRU-L1", "star_system_name": "Stanton", "terminal_name": "CRU-L1 Refinery", "value": 9},
		},
		RefineryMethods: []map[string]any{
			{"name": "Dinyx Solventation", "code": "DIN", "rating_yield": 3, "rating_cost": 1, "rating_speed": 1},
		},
	}
	if _, err := SyncUexPayload(conn, payload); err != nil {
		t.Fatalf("SyncUexPayload: %v", err)
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: os.DevNull}); err != nil {
		t.Fatalf("Consolidate: %v", err)
	}

	// Verify item_profiles received min_buy_price & terminal from UEX items_prices_all.
	var minPrice float64
	var minTerm string
	if err := conn.QueryRow(`SELECT min_buy_price, min_buy_terminal FROM item_profiles WHERE canonical_name = 'FR-76'`).Scan(&minPrice, &minTerm); err != nil {
		t.Fatalf("FR-76 price: %v", err)
	}
	if minPrice != 81000 || minTerm != "CenterMass Area 18" {
		t.Fatalf("unexpected FR-76 price: %v @ %q", minPrice, minTerm)
	}

	// Verify ship rental price survived consolidate.
	var rentPrice float64
	if err := conn.QueryRow(`
		SELECT p.price FROM prices p JOIN entities e ON e.id = p.commodity_entity_id
		WHERE e.canonical_name = 'Cutlass Black' AND p.side = 'rent'
	`).Scan(&rentPrice); err != nil {
		t.Fatalf("Cutlass Black rent price: %v", err)
	}
	if rentPrice != 42000 {
		t.Fatalf("expected rent 42000, got %v", rentPrice)
	}

	// Verify ship hardpoints_json fact.
	var hp string
	if err := conn.QueryRow(`
		SELECT f.value_text FROM facts f JOIN entities e ON e.id = f.entity_id
		WHERE e.canonical_name = 'Cutlass Black' AND f.key = 'hardpoints_json'
	`).Scan(&hp); err != nil {
		t.Fatalf("hardpoints_json: %v", err)
	}
	if !strings.Contains(hp, "2x S3") || !strings.Contains(hp, "1x S2") {
		t.Fatalf("unexpected hardpoints_json: %q", hp)
	}

	// Verify refinery bonus fact + methods document.
	var topStations string
	if err := conn.QueryRow(`
		SELECT f.value_text FROM facts f JOIN entities e ON e.id = f.entity_id
		WHERE e.canonical_name = 'Quantanium' AND f.key = 'refinery_top_stations'
	`).Scan(&topStations); err != nil {
		t.Fatalf("refinery_top_stations: %v", err)
	}
	if !strings.Contains(topStations, "CRU-L1 (+9%)") {
		t.Fatalf("unexpected refinery_top_stations: %q", topStations)
	}
	var docCount int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM documents WHERE title = 'Refinery Methods (精炼方式对比)'`).Scan(&docCount)
	if docCount != 1 {
		t.Fatalf("expected refinery methods doc, got %d", docCount)
	}
}

package query

import (
	"slices"
	"testing"
)

func TestItemTypeFilterTermsAliases(t *testing.T) {
	if got := itemTypeFilterTerms("ShipWeapon"); !slices.Equal(got, []string{"WeaponGun"}) {
		t.Errorf("ShipWeapon -> %v, want [WeaponGun]", got)
	}
	if got := itemTypeFilterTerms("MiningLaser"); !slices.Equal(got, []string{"WeaponMining", "MiningLaser"}) {
		t.Errorf("MiningLaser -> %v, want [WeaponMining MiningLaser]", got)
	}
	if got := itemTypeFilterTerms("WeaponMining"); !slices.Equal(got, []string{"WeaponMining", "MiningLaser"}) {
		t.Errorf("WeaponMining -> %v, want [WeaponMining MiningLaser]", got)
	}
	if got := itemTypeFilterTerms("FPSWeapon"); !slices.Equal(got, []string{"WeaponPersonal", "FPSWeapon"}) {
		t.Errorf("FPSWeapon -> %v, want [WeaponPersonal FPSWeapon]", got)
	}
	if got := itemTypeFilterTerms("WeaponPersonal"); !slices.Equal(got, []string{"WeaponPersonal", "FPSWeapon"}) {
		t.Errorf("WeaponPersonal -> %v, want [WeaponPersonal FPSWeapon]", got)
	}
	if got := itemTypeFilterTerms("Shield"); !slices.Equal(got, []string{"Shield"}) {
		t.Errorf("Shield -> %v, want [Shield]", got)
	}
}

func TestCareerFilterTermsExpansion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"货运", "Transporter"},
		{"cargo", "Freight"},
		{"战斗", "Combat"},
		{"挖矿", "Mining"},
		{"拆船", "Salvage"},
		{"医疗", "Medical"},
		{"探索", "Exploration"},
		{"多功能", "Multi-Role"},
	}
	for _, tc := range cases {
		terms := careerFilterTerms(tc.in)
		if !slices.Contains(terms, tc.want) {
			t.Errorf("careerFilterTerms(%q) = %v, expected to contain %q", tc.in, terms, tc.want)
		}
	}
}

func TestFilterAndRelationValidationGuards(t *testing.T) {
	if _, _, err := FilterEntitiesWithMeta(nil, FilterEntitiesParams{Kind: "ships"}); err == nil {
		t.Fatalf("expected error for invalid kind=ships")
	}
	if _, _, err := FilterEntitiesWithMeta(nil, FilterEntitiesParams{Kind: "item", SortBy: "cargo_scu"}); err == nil {
		t.Fatalf("expected error for cross-kind sort_by=cargo_scu on kind=item")
	}
	if _, _, err := FilterEntitiesWithMeta(nil, FilterEntitiesParams{Kind: "location", SortBy: "size"}); err == nil {
		t.Fatalf("expected error for unsupported sort_by on kind=location")
	}
	if _, err := QueryRelationsByKind(nil, "Anvil Carrack", "ship", "", "sideways", "", 10); err == nil {
		t.Fatalf("expected error for invalid direction=sideways")
	}
	if _, err := TerminalPrices(nil, "Area 18 TDD", "selling"); err == nil {
		t.Fatalf("expected error for invalid side=selling")
	}
}

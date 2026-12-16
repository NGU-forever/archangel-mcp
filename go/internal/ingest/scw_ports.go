package ingest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var trackedPortTypes = map[string]string{
	"Shield":          "Shield",
	"QuantumDrive":    "QuantumDrive",
	"PowerPlant":      "PowerPlant",
	"Cooler":          "Cooler",
	"Radar":           "Radar",
	"WeaponGun":       "WeaponGun",
	"Turret":          "Turret",
	"TurretBase":      "Turret",
	"MissileLauncher": "MissileLauncher",
	"WeaponMining":    "WeaponMining",
	"SalvageHead":     "SalvageHead",
}

func summarizeVehiclePorts(raw any) string {
	ports := anyx.Slice(raw)
	if len(ports) == 0 {
		return ""
	}
	counts := map[string]map[int]int{}
	for _, pRaw := range ports {
		p := anyx.StringMap(pRaw)
		if p == nil {
			continue
		}
		cat := trackedPortTypes[strings.TrimSpace(anyx.String(p["type"]))]
		if cat == "" {
			for _, ctRaw := range anyx.Slice(p["compatible_types"]) {
				ct := anyx.StringMap(ctRaw)
				if ct == nil {
					continue
				}
				if mapped := trackedPortTypes[strings.TrimSpace(anyx.String(ct["type"]))]; mapped != "" {
					cat = mapped
					break
				}
			}
		}
		if cat == "" {
			continue
		}
		size := 0
		if szMap := anyx.StringMap(p["sizes"]); szMap != nil {
			if n := maybeFloat(szMap["max"]); n != nil && *n > 0 {
				size = int(*n)
			}
		}
		if counts[cat] == nil {
			counts[cat] = map[int]int{}
		}
		counts[cat][size]++
	}
	if len(counts) == 0 {
		return ""
	}
	summary := map[string][]string{}
	for cat, bySize := range counts {
		sizes := make([]int, 0, len(bySize))
		for s := range bySize {
			sizes = append(sizes, s)
		}
		sort.Sort(sort.Reverse(sort.IntSlice(sizes)))
		for _, s := range sizes {
			if s > 0 {
				summary[cat] = append(summary[cat], fmt.Sprintf("%dx S%d", bySize[s], s))
			} else {
				summary[cat] = append(summary[cat], fmt.Sprintf("%dx", bySize[s]))
			}
		}
	}
	b, err := json.Marshal(summary)
	if err != nil {
		return ""
	}
	return string(b)
}

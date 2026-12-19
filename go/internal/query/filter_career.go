package query

import (
	"strings"
)

// careerFilterTerms expands a normalized career/role family (CN or EN) into
// the labels stored in ship_profiles.career and ship_profiles.foci.
func careerFilterTerms(career string) []string {
	switch strings.ToLower(strings.TrimSpace(career)) {
	case "cargo", "hauling", "freight", "transport", "transporter", "货运", "拉货", "运输", "货船":
		return []string{"Cargo", "Transporter", "Transport", "Freight", "Hauling"}
	case "combat", "fighter", "bounty", "战斗", "战斗机", "赏金", "打架":
		return []string{"Combat", "Fighter", "Gunship", "Bomber", "Interceptor"}
	case "mining", "miner", "挖矿", "采矿", "矿船":
		return []string{"Mining"}
	case "salvage", "salvager", "打捞", "拆船":
		return []string{"Salvage"}
	case "medical", "medic", "ambulance", "医疗", "救护":
		return []string{"Medical"}
	case "exploration", "explorer", "探索", "探险", "勘探":
		return []string{"Exploration", "Expedition", "Pathfinder"}
	case "support", "refuel", "repair", "支援", "补给", "维修":
		return []string{"Support", "Refuel", "Repair"}
	case "industrial", "工业":
		return []string{"Industrial", "Mining", "Salvage", "Refining"}
	case "multi-role", "multirole", "multi_role", "多功能", "全能", "综合":
		return []string{"Multi-Role"}
	case "racing", "race", "competition", "竞速", "赛船":
		return []string{"Competition", "Racing"}
	case "starter", "新手", "入门":
		return []string{"Starter"}
	case "ground", "地面", "载具":
		return []string{"Ground"}
	default:
		return []string{career}
	}
}

// careerWhere builds the OR-ed career/foci predicate for ship filters.
func careerWhere(args []any, terms []string, careerCol, fociCol string) (string, []any) {
	ors := make([]string, 0, len(terms))
	for _, term := range terms {
		ors = append(ors, "COALESCE("+careerCol+", '') LIKE ? COLLATE NOCASE OR COALESCE("+fociCol+", '') LIKE ? COLLATE NOCASE")
		args = append(args, "%"+term+"%", "%"+term+"%")
	}
	return " AND (" + strings.Join(ors, " OR ") + ")", args
}

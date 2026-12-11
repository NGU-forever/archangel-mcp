package query

import (
	"strings"
)

// careerFilterTerms expands a normalized career family into every label the
// profile writers may store. The live DB records cargo ships as "Transporter"
// while the extractor normalizes 运输/货船 to "Cargo", so a naive LIKE misses
// the whole family.
func careerFilterTerms(career string) []string {
	switch strings.ToLower(strings.TrimSpace(career)) {
	case "cargo":
		return []string{"Cargo", "Transporter", "Transport", "Freight", "Hauling"}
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

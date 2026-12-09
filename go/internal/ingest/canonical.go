package ingest

import (
	"regexp"
	"strings"
	"unicode"
)

// spellingAliases folds British/US spelling drift that otherwise splits ores
// and materials into two entities.
var spellingAliases = map[string]string{
	"aluminium": "aluminum",
	"caesium":   "cesium",
	"sulphur":   "sulfur",
	"sulphide":  "sulfide",
	"colour":    "color",
	"fibre":     "fiber",
	"plough":    "plow",
}

// shipManufacturerPrefixes strips the manufacturer token from a ship name to
// build an alignment aid ("Aegis Gladius" -> "gladius"). Longest first.
var shipManufacturerPrefixes = []string{
	"roberts space industries", "consolidated outland", "crusader industries",
	"musashi industrial", "aegis dynamics", "anvil aerospace", "origin jumpworks",
	"drake interplanetary", "mirai", "greycat", "tumbril", "kruger", "esperia",
	"gatac", "argo", "banu", "aegis", "anvil", "origin", "drake", "misc",
	"rsi", "crusader", "musashi", "consolidated",
}

var htmlTagRE = regexp.MustCompile(`<[^>]*>`)

func nameTokens(raw string) []string {
	text := htmlTagRE.ReplaceAllString(raw, " ")
	text = strings.ToLower(text)
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// NormalizeCanonicalKey produces the stable identity key for an entity:
// lower-case alphanumerics only, so spacing/punctuation variants collapse
// ("Area 18" == "Area18", "600i - Explorer" == "600i Explorer").
func NormalizeCanonicalKey(kind, raw string) string {
	_ = kind
	tokens := nameTokens(raw)
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	for _, tok := range tokens {
		if fixed, ok := spellingAliases[tok]; ok {
			tok = fixed
		}
		b.WriteString(tok)
	}
	return b.String()
}

// CanonicalDisplayName trims and collapses whitespace, keeping the original
// casing for display (identity lives in NormalizeCanonicalKey).
func CanonicalDisplayName(raw string) string {
	text := htmlTagRE.ReplaceAllString(raw, " ")
	return strings.Join(strings.Fields(text), " ")
}

// IsRejectedEntityName flags placeholders and localization description strings
// that must never become canonical entities.
func IsRejectedEntityName(raw string) bool {
	name := strings.TrimSpace(raw)
	if name == "" {
		return true
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(name, "<=") || strings.HasPrefix(name, "@") {
		return true
	}
	if strings.HasPrefix(lower, "placeholder") || strings.HasPrefix(lower, "test_") {
		return true
	}
	if lower == "unknown" || lower == "n/a" || lower == "null" {
		return true
	}
	if strings.HasSuffix(lower, " description.") || strings.HasSuffix(lower, " description") {
		return true
	}
	if strings.Contains(name, "=>") && strings.Contains(name, "<") {
		return true
	}
	return false
}

// ShipShortKey returns the manufacturer-prefix-free key (plus true) for ship
// names such as "Aegis Gladius" -> "gladius". It never strips a cockpit module
// name (handled by the caller) and returns "" when no prefix matches.
func ShipShortKey(raw string) (string, bool) {
	tokens := nameTokens(raw)
	if len(tokens) == 0 {
		return "", false
	}
	joined := strings.Join(tokens, " ")
	for _, prefix := range shipManufacturerPrefixes {
		if strings.HasPrefix(joined, prefix+" ") {
			rest := strings.TrimSpace(strings.TrimPrefix(joined, prefix))
			if rest == "" {
				return "", false
			}
			return NormalizeCanonicalKey("ship", rest), true
		}
	}
	return "", false
}

// ShipModuleName reports whether a ship name is a detachable module/room rather
// than a hull. UEX sells these separately while SCW does not, so they must never
// be merged into the parent ship by prefix stripping.
func ShipModuleName(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.Contains(lower, " module")
}

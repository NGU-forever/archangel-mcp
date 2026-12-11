package orchestrate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// Projection is a primary-specific presentation of evidence.
type Projection struct {
	Headline string
	Facts    []FactBlock
	Draft    string
	Missing  []string
	Warnings []string
}

// EvidenceProjector maps worker evidence into answer_blocks/draft for one domain.
type EvidenceProjector interface {
	Supports(primary string) bool
	Project(st *State) Projection
}

var projectors = []EvidenceProjector{
	operatorProjector{},
	missionProjector{},
	tradeProjector{},
	dataToolProjector{},
}

// dataToolProjector renders the consolidated-data tools (filter / relations /
// blueprint chain). It only announces itself through Project when one of those
// tools is actually present in st.Evidence, so answer-bypass paths and legacy
// mission/ship/trade questions keep their existing facts and drafts.
type dataToolProjector struct{}

func (dataToolProjector) Supports(string) bool { return true }

func (dataToolProjector) Project(st *State) Projection {
	switch {
	case hasEvidenceTool(st, "sc_filter_entities"), hasEvidenceTool(st, "sc_locations"):
		return projectFilter(st)
	case hasEvidenceTool(st, "sc_blueprint_chain"):
		return projectBlueprint(st)
	case hasEvidenceTool(st, "sc_query_relations"):
		return projectRelations(st)
	default:
		return Projection{}
	}
}

func projectFor(st *State) (Projection, bool) {
	for _, p := range projectors {
		if p.Supports(st.Primary) {
			proj := p.Project(st)
			if len(proj.Facts) > 0 || proj.Draft != "" || len(proj.Missing) > 0 {
				return proj, true
			}
			continue
		}
	}
	return Projection{}, false
}

func evidenceByTool(st *State, tool string) []map[string]any {
	out := []map[string]any{}
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != tool {
			continue
		}
		out = append(out, anyx.Maps(ev["data"])...)
	}
	return out
}

func evidenceMetaByTool(st *State, tool string) map[string]any {
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != tool {
			continue
		}
		if m, ok := ev["meta"].(map[string]any); ok {
			return m
		}
	}
	return nil
}

// evidenceDataByTool returns the raw data payload of the first matching
// evidence row. Unlike evidenceByTool it also supports object-shaped data such
// as sc_blueprint_chain's single bundle.
func evidenceDataByTool(st *State, tool string) any {
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) == tool {
			return ev["data"]
		}
	}
	return nil
}

func hasEvidenceTool(st *State, tool string) bool {
	if st == nil {
		return false
	}
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) == tool {
			return true
		}
	}
	return false
}

// entityDisplayName renders canonical + localized names without inventing any.
// Mission rows never lead with the internal debug_name.
func entityDisplayName(row map[string]any) string {
	if anyx.FirstField(row, "title", "title_zh") != "" || anyx.String(row["kind"]) == "mission" {
		return query.MissionDisplayTitle(row)
	}
	name := anyx.FirstField(row, "canonical_name", "name", "title", "debug_name")
	zh := anyx.FirstField(row, "display_zh", "zh_name", "title_zh")
	if name == "" {
		return zh
	}
	if zh == "" || zh == name {
		return name
	}
	return name + "（" + zh + "）"
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	case string:
		switch t {
		case "1", "true", "yes", "y":
			return true
		}
	}
	return false
}

func joinNonEmpty(parts []string, sep string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = asString(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func formatNum(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		if t == "" || t == "<nil>" {
			return ""
		}
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case float32:
		return formatNum(float64(t))
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	default:
		s := fmt.Sprintf("%v", v)
		if s == "" || s == "<nil>" {
			return ""
		}
		return s
	}
}

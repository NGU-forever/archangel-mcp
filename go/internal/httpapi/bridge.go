package httpapi

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/orchestrate"
)

var allowedIntents = map[string]struct{}{
	"": {}, "lookup": {}, "filter": {}, "compare": {}, "trade_plan": {},
	"blueprint_chain": {}, "mission_lookup": {}, "guide": {},
}

var allowedFormats = map[string]struct{}{"": {}, "markdown": {}, "json": {}}

// AskRequest is contract A plus the optional multi-user session key.
type AskRequest struct {
	Question    string         `json:"question"`
	Entities    []string       `json:"entities,omitempty"`
	Intent      string         `json:"intent,omitempty"`
	Constraints map[string]any `json:"constraints,omitempty"`
	Format      string         `json:"format,omitempty"`
	SessionID   string         `json:"session_id,omitempty"`
}

func (r *AskRequest) normalize() error {
	r.Question = strings.TrimSpace(r.Question)
	r.Intent = strings.ToLower(strings.TrimSpace(r.Intent))
	r.Format = strings.ToLower(strings.TrimSpace(r.Format))
	r.SessionID = strings.TrimSpace(r.SessionID)
	if r.Question == "" {
		return fmt.Errorf("question is required")
	}
	if _, ok := allowedIntents[r.Intent]; !ok {
		return fmt.Errorf("intent must be one of lookup|filter|compare|trade_plan|blueprint_chain|mission_lookup|guide")
	}
	if _, ok := allowedFormats[r.Format]; !ok {
		return fmt.Errorf("format must be markdown or json")
	}
	if len(r.Entities) > 4 {
		return fmt.Errorf("entities accepts at most 4 values")
	}
	if len(r.SessionID) > 256 {
		return fmt.Errorf("session_id is too long (max 256)")
	}
	if r.Entities == nil {
		r.Entities = []string{}
	}
	cleaned := r.Entities[:0]
	for _, entity := range r.Entities {
		if entity = strings.TrimSpace(entity); entity != "" {
			cleaned = append(cleaned, entity)
		}
	}
	r.Entities = cleaned
	if r.Format == "" {
		r.Format = "markdown"
	}
	return nil
}

// buildAskInput bridges the structured contract to the current
// orchestrate.AskInput (Question/Primary/Slots) without touching Module 1.
func buildAskInput(req AskRequest, focus *SessionFocus) orchestrate.AskInput {
	entities := append([]string(nil), req.Entities...)
	if len(entities) == 0 && focus != nil && isPronounFollowup(req.Question) {
		entities = append(entities, focus.Entities...)
	}
	question := strings.TrimSpace(req.Question)
	if len(entities) > 0 && !mentionsAll(question, entities) {
		question = strings.Join(entities, " vs ") + " " + question
	}
	if req.Intent == "compare" && len(entities) > 1 && !strings.Contains(question, "对比") {
		question = strings.TrimSpace(question + " 对比")
	}
	slots := map[string]any{}
	for key, value := range req.Constraints {
		slots[key] = value
	}
	return orchestrate.AskInput{
		Question:    question,
		Primary:     primaryForIntent(req.Intent),
		Slots:       slots,
		DetailLevel: "brief",
		TraceLevel:  "none",
	}
}

func primaryForIntent(intent string) string {
	switch intent {
	case "trade_plan":
		return "trade_route"
	case "blueprint_chain":
		return "blueprint"
	case "mission_lookup":
		return "mission_money"
	case "guide":
		return "howto"
	default:
		return ""
	}
}

func isPronounFollowup(question string) bool {
	for _, cue := range []string{"它", "他", "她", "这艘", "那艘", "这船", "那船", "这个", "那个", "该船", "该", "此船", "刚才", "上面", "同一艘"} {
		if strings.Contains(question, cue) {
			return true
		}
	}
	return false
}

func mentionsAll(question string, entities []string) bool {
	lower := strings.ToLower(question)
	for _, entity := range entities {
		if !strings.Contains(lower, strings.ToLower(strings.TrimSpace(entity))) {
			return false
		}
	}
	return true
}

func focusEntities(res orchestrate.AskResult, requested []string) []string {
	if len(requested) > 0 {
		return append([]string(nil), requested...)
	}
	if res.Audit == nil {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(res.Audit.BoundEntities))
	for _, binding := range res.Audit.BoundEntities {
		name := strings.TrimSpace(binding.CanonicalName)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func gameVersion(res orchestrate.AskResult) string {
	if res.Audit != nil && res.Audit.FreshnessGate.GameVersion != "" {
		return res.Audit.FreshnessGate.GameVersion
	}
	if version, ok := res.Meta["as_of"].(string); ok {
		return version
	}
	return ""
}

func verificationOK(res orchestrate.AskResult) bool {
	if res.Audit == nil {
		return res.OK
	}
	return res.OK && res.Audit.VerificationOK
}

func staleResult(res orchestrate.AskResult) bool {
	return res.Audit != nil && res.Audit.FreshnessGate.Stale
}

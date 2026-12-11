package orchestrate

import (
	"time"

	"github.com/frankxiong/sc-search/internal/query"
)

// Phase is a deterministic orchestrate state-machine step.
type Phase string

const (
	PhaseClassify  Phase = "classify"
	PhaseAnswer    Phase = "answer"
	PhaseRoute     Phase = "route"
	PhaseWorker    Phase = "worker"
	PhaseRetry     Phase = "retry"
	PhaseFollowup  Phase = "followup"
	PhasePresent   Phase = "present"
	PhaseAwaitUser Phase = "await_user"
	PhaseDone      Phase = "done"
	PhaseFailed    Phase = "failed"
)

const (
	StatusCompleted    = "completed"
	StatusAwaitingUser = "awaiting_user"
	StatusPartial      = "partial"
	StatusFailed       = "failed"
	// StatusNotFact means the message is chitchat/opinion with no fact lookup;
	// hosts should reply conversationally and must not cite the local DB.
	StatusNotFact = "not_fact"
)

// AskInput is the public sc_ask request. The Entity/Intent/Constraints/Format
// fields are the v0.2 dual-track fast path; existing Question/Primary/Slots
// callers keep working unchanged.
type AskInput struct {
	Question    string
	Entities    []string
	Intent      string
	Constraints map[string]any
	Format      string
	Primary     string
	Slots       map[string]any
	DetailLevel string
	TraceLevel  string // none | compact | full
}

// BrowserGate tells the host whether/when to open interactive sites.
type BrowserGate struct {
	Needed        bool             `json:"needed"`
	WaitConfirm   bool             `json:"wait_confirm"`
	LeaveOpen     bool             `json:"leave_open"`
	HandoffToUser bool             `json:"handoff_to_user"`
	Site          string           `json:"site,omitempty"`
	StartURL      string           `json:"start_url,omitempty"`
	SearchTerm    string           `json:"search_term,omitempty"`
	Resources     []map[string]any `json:"resources,omitempty"`
}

// FactBlock is one verifiable fact for answer_blocks.
type FactBlock struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// AnswerBlocks is a structured draft scaffold for hosts.
type AnswerBlocks struct {
	Headline string      `json:"headline"`
	Facts    []FactBlock `json:"facts"`
	Warnings []string    `json:"warnings,omitempty"`
	Sources  []string    `json:"sources,omitempty"`
	Version  string      `json:"version,omitempty"`
	Missing  []string    `json:"missing,omitempty"`
}

// TraceEvent is one full-trace decision record.
type TraceEvent struct {
	Phase      Phase  `json:"phase"`
	Decision   string `json:"decision,omitempty"`
	Reason     string `json:"reason,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

// TraceSummary is the compact (or full) execution trace.
type TraceSummary struct {
	Phases         []Phase      `json:"phases"`
	Mode           string       `json:"mode"`
	ReplanCount    int          `json:"replan_count"`
	SlotRetryCount int          `json:"slot_retry_count"`
	DurationMs     int64        `json:"duration_ms"`
	Events         []TraceEvent `json:"events,omitempty"`
}

// AskResult is the flat sc_ask response envelope.
type AskResult struct {
	OK           bool             `json:"ok"`
	Status       string           `json:"status"`
	Primary      string           `json:"primary"`
	Slots        map[string]any   `json:"slots"`
	Path         string           `json:"path"`
	AnswerDraft  string           `json:"answer_draft"`
	AnswerBlocks AnswerBlocks     `json:"answer_blocks"`
	Evidence     []map[string]any `json:"evidence,omitempty"`
	Meta         map[string]any   `json:"meta"`
	Browser      BrowserGate      `json:"browser"`
	FollowUps    []string         `json:"follow_ups,omitempty"`
	Trace        TraceSummary     `json:"trace"`
	Error        *AskError        `json:"error,omitempty"`
	Audit        *AuditReport     `json:"audit,omitempty"`
}

// Policy holds hard limits for the state machine.
type Policy struct {
	MaxSteps     int
	MaxReplan    int
	MaxSlotRetry int
	AllowRetry   bool
}

// DefaultPolicy returns v1 limits from the design doc.
func DefaultPolicy() Policy {
	return Policy{
		MaxSteps:     12,
		MaxReplan:    1,
		MaxSlotRetry: 1,
		AllowRetry:   true,
	}
}

// State is the in-memory orchestration state for one Ask.
type State struct {
	Question string
	Primary  string
	Slots    map[string]any
	Detail   string
	Phase    Phase

	PlanIntent string
	Bypass     bool
	Mode       string // answer_bypass | route_worker

	// Route is the Stage-2 classification decision. Ask consumes the Compat*
	// fields in Phase 2; the ideal fields become live once the conditional DAG
	// lands.
	Route *query.RouteDecision

	Answer   map[string]any
	Plan     map[string]any
	Worker   map[string]any
	Evidence []map[string]any
	Meta     map[string]any
	Browser  BrowserGate

	Draft      string
	Blocks     AnswerBlocks
	FollowUps  []string
	Status     string
	Path       string
	Warnings   []string
	Missing    []string
	FailReason string
	AskError   *AskError

	ReplanCount    int
	SlotRetryCount int
	RetryKind      string // replan | slot_retry | ""
	Trace          []TraceEvent

	// v0.2 dual-track / session focus state.
	InputEntities []string
	InputIntent   string
	Constraints   map[string]any
	Focus         *FocusStack
	FocusBinding  *EntityBindingAudit
	ExtraBindings []EntityBindingAudit
	Operator      *OperatorResult
	ScopeExpanded bool
	FollowupNotes []string

	// Audit tracking: constraints captured before any relaxation plus the
	// slots the retry policy actually removed.
	RequestedConstraints map[string]any
	RelaxedConstraints   []string
	FallbackNotes        []string
	Audit                *AuditReport

	TradeProfit map[string]any // deterministic trade calculator output

	projDraft string // internal projector draft between buildBlocks and buildDraft
	startedAt time.Time
}

func terminal(p Phase) bool {
	return p == PhaseDone || p == PhaseFailed || p == PhaseAwaitUser
}

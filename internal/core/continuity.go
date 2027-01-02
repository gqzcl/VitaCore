package core

import "time"

type BriefMemory struct {
	Focus    string    `json:"focus,omitempty"`
	Reviewed bool      `json:"nightly_focus,omitempty"`
	ID       string    `json:"id"`
	Scope    string    `json:"scope_domain"`
	Kind     string    `json:"kind"`
	Tier     string    `json:"tier"`
	Summary  string    `json:"summary"`
	Occurred time.Time `json:"occurred_at"`
}

type Trial struct {
	ID        string    `json:"trial_id"`
	Scope     string    `json:"scope_domain"`
	Revision  int       `json:"revision"`
	Round     int       `json:"round"`
	Status    string    `json:"status"`
	Occasion  string    `json:"occasion"`
	Method    string    `json:"method"`
	Prompt    string    `json:"prompt,omitempty"`
	Ends      time.Time `json:"ends_at"`
	Helpful   int       `json:"helpful"`
	Mixed     int       `json:"mixed"`
	Unhelpful int       `json:"unhelpful"`
	Evidence  []string  `json:"evidence_ids,omitempty"`
}

type Continuity struct {
	Timeline    []Observation `json:"timeline,omitempty"`
	Recent      []BriefMemory `json:"recent_memories,omitempty"`
	Impressions []BriefMemory `json:"impressions,omitempty"`
	Trials      []Trial       `json:"practice_trials,omitempty"`
	Unavailable bool          `json:"continuity_degraded,omitempty"`
}

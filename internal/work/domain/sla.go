package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// EscalationStep is one rung of the ladder after a breach.
type EscalationStep struct {
	AfterMinutes int    `json:"after_minutes"`
	Label        string `json:"label"`
}

// SLAProfile is tenant-owned timing for warn, breach and escalation.
type SLAProfile struct {
	ID                 uuid.UUID
	TenantID           uuid.UUID
	Name               string
	WarnAfterMinutes   int
	BreachAfterMinutes int
	EscalationLadder   []EscalationStep
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// NewSLAProfile validates and returns a profile.
func NewSLAProfile(id, tenantID uuid.UUID, name string, warnAfter, breachAfter int, ladder []EscalationStep, now time.Time) (*SLAProfile, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
		return nil, ErrSLAProfileInvalid.WithFields(map[string]string{"id": "is required"})
	}
	p := &SLAProfile{ID: id, TenantID: tenantID, CreatedAt: storable(now)}
	if err := p.Update(name, warnAfter, breachAfter, ladder, now); err != nil {
		return nil, err
	}
	return p, nil
}

// Update replaces the editable properties of the profile.
func (p *SLAProfile) Update(name string, warnAfter, breachAfter int, ladder []EscalationStep, now time.Time) error {
	fields := map[string]string{}
	clean, problem := cleanName(name)
	if problem != "" {
		fields["name"] = problem
	}
	if warnAfter <= 0 {
		fields["warn_after_minutes"] = "must be greater than 0"
	}
	if breachAfter <= warnAfter {
		fields["breach_after_minutes"] = "must be greater than warn_after_minutes"
	}
	steps, stepFields := cleanLadder(ladder)
	for k, v := range stepFields {
		fields[k] = v
	}
	if len(fields) > 0 {
		return ErrSLAProfileInvalid.WithFields(fields)
	}
	p.Name, p.WarnAfterMinutes, p.BreachAfterMinutes = clean, warnAfter, breachAfter
	p.EscalationLadder = steps
	p.UpdatedAt = storable(now)
	return nil
}

func cleanLadder(in []EscalationStep) ([]EscalationStep, map[string]string) {
	if in == nil {
		return []EscalationStep{}, nil
	}
	fields := map[string]string{}
	out := make([]EscalationStep, 0, len(in))
	prev := 0
	for i, step := range in {
		prefix := fmt.Sprintf("escalation_ladder[%d]", i)
		if step.AfterMinutes <= prev {
			fields[prefix+".after_minutes"] = "must increase with each step"
		}
		label := strings.TrimSpace(step.Label)
		if label == "" || len(label) > 80 {
			fields[prefix+".label"] = "must be between 1 and 80 characters"
		}
		prev = step.AfterMinutes
		out = append(out, EscalationStep{AfterMinutes: step.AfterMinutes, Label: label})
	}
	return out, fields
}

// LadderJSON is the escalation ladder as stored JSON.
func (p *SLAProfile) LadderJSON() ([]byte, error) {
	if p.EscalationLadder == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(p.EscalationLadder)
}

// ParseLadderJSON loads the ladder from storage.
func ParseLadderJSON(raw []byte) ([]EscalationStep, error) {
	if len(raw) == 0 {
		return []EscalationStep{}, nil
	}
	var steps []EscalationStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, ErrSLAProfileInvalid.WithFields(map[string]string{"escalation_ladder": "is not valid JSON"})
	}
	cleaned, fields := cleanLadder(steps)
	if len(fields) > 0 {
		return nil, ErrSLAProfileInvalid.WithFields(fields)
	}
	return cleaned, nil
}

// DeadlinesFrom returns warn and breach timestamps measured from start.
func (p *SLAProfile) DeadlinesFrom(start time.Time) (warnAt, breachAt time.Time) {
	start = storable(start)
	return start.Add(time.Duration(p.WarnAfterMinutes) * time.Minute),
		start.Add(time.Duration(p.BreachAfterMinutes) * time.Minute)
}

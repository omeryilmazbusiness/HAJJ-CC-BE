package domain

import "github.com/google/uuid"

// Overview is one line of the contractor directory with the numbers beside it.
type Overview struct {
	ID      uuid.UUID
	Name    string
	Status  string
	Profile Profile

	SectorIDs []uuid.UUID
	Camps     int
	Tents     int
	// Parts counts the parts of tents that the contractor holds, PartsApproved those handed over.
	Parts, PartsApproved int

	ActiveContracts int
	// PapersDue counts papers that have expired or do so within 30 days.
	PapersDue int

	OpenIssues, CriticalIssues, ResolvedIssues int
	AvgResolutionHours                         *float64
}

// Scope is where a contractor works and how far the handover is.
type Scope struct {
	Camps []ScopeCamp
	Parts []ScopePart
}

type ScopeCamp struct {
	CampID          uuid.UUID
	Tents           int
	Parts, Approved int
}

type ScopePart struct {
	Component                               string
	Pending, InProgress, Approved, Rejected int
}

// CampPart is one part of a tent with whoever holds it.
type CampPart struct {
	TentID           uuid.UUID
	TentNumber       int
	Component        string
	ContractorID     uuid.UUID
	Name, Work, Call string
	HandoverStatus   string
}

package domain

import (
	"time"

	"github.com/google/uuid"
)

// Member binds a user (typically Contractor Admin) to a contractor for portal access.
type Member struct {
	TenantID     uuid.UUID
	ContractorID uuid.UUID
	UserID       uuid.UUID
	FullName     string
	Email        string
	CreatedAt    time.Time
}

// PortfolioItem is one tent component assigned to the contractor.
type PortfolioItem struct {
	TentID         uuid.UUID
	CampID         uuid.UUID
	PlaceCode      string
	Component      string
	HandoverStatus string
}

// KPI summarizes a contractor's operational footprint and QMS performance.
type KPI struct {
	ContractorID         uuid.UUID
	AssignedTents        int
	AssignedComponents   int
	ActiveContracts      int
	ExpiringDocuments30d int
	TotalIssues          int
	OpenIssues           int
	ResolvedIssues       int
	CriticalOpenIssues   int
	AvgResolutionHours   *float64
}

// PortalIssue is a QMS issue visible to a contractor in their portal.
type PortalIssue struct {
	ID                uuid.UUID
	Title             string
	Status            string
	Severity          string
	EffectiveSeverity string
	Category          string
	PlaceCode         string
	CreatedAt         time.Time
	ResolvedAt        *time.Time
}

// PortalSummary is what a contractor user sees in their portal home.
type PortalSummary struct {
	ContractorID   uuid.UUID
	ContractorName string
	Status         string
	Profile        Profile
	KPI            KPI
}

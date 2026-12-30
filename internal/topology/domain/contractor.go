package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// ContractorStatus is whether the contractor may still be assigned.
type ContractorStatus string

const (
	ContractorActive   ContractorStatus = "active"
	ContractorInactive ContractorStatus = "inactive"
)

// Contractor is a thin directory entry for who installs or maintains a
// tent component. Full profiles (contacts, contracts, SLAs) belong to a
// later module; this record is enough to hang a responsibility on a tent.
type Contractor struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Name      string
	Status    ContractorStatus
	LogoKey   string // where the logo stands in the storage, "" without one
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewContractor validates and returns a contractor of the tenant.
func NewContractor(id, tenantID uuid.UUID, name, status string, now time.Time) (*Contractor, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
		return nil, errNodeIDs
	}
	c := &Contractor{ID: id, TenantID: tenantID, CreatedAt: storable(now)}
	if err := c.Update(name, status, now); err != nil {
		return nil, err
	}
	return c, nil
}

// Update replaces the editable properties of the contractor.
func (c *Contractor) Update(name, status string, now time.Time) error {
	fields := map[string]string{}
	clean, problem := cleanName(name)
	if problem != "" {
		fields["name"] = problem
	}
	st, ok := parseContractorStatus(status)
	if !ok {
		fields["status"] = "must be active or inactive"
	}
	if len(fields) > 0 {
		return ErrContractorInvalid.WithFields(fields)
	}
	c.Name, c.Status, c.UpdatedAt = clean, st, storable(now)
	return nil
}

// ReplaceLogo keeps where the logo stands, "" for none, and returns where the
// one before it stood.
func (c *Contractor) ReplaceLogo(key string, now time.Time) (previous string) {
	previous, c.LogoKey, c.UpdatedAt = c.LogoKey, key, storable(now)
	return previous
}

func parseContractorStatus(raw string) (ContractorStatus, bool) {
	st := ContractorStatus(strings.TrimSpace(raw))
	switch st {
	case ContractorActive, ContractorInactive:
		return st, true
	}
	return "", false
}

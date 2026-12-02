package domain

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Contract statuses.
const (
	ContractDraft      = "draft"
	ContractActive     = "active"
	ContractExpired    = "expired"
	ContractTerminated = "terminated"
)

var ContractStatuses = []string{ContractDraft, ContractActive, ContractExpired, ContractTerminated}

// Contract is one commercial agreement between the tenant and a contractor.
type Contract struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	ContractorID uuid.UUID
	SeasonID     uuid.UUID // optional
	ContractNo   string
	Title        string
	Status       string
	StartsOn     time.Time
	EndsOn       time.Time
	ValueAmount  int64
	Currency     string
	ScopeSummary string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// NewContract validates and builds a contractor contract.
func NewContract(
	id, tenantID, contractorID, seasonID uuid.UUID,
	contractNo, title, status string,
	startsOn, endsOn time.Time,
	valueAmount int64, currency, scopeSummary string,
	now time.Time,
) (*Contract, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || contractorID == uuid.Nil {
		return nil, ErrContractInvalid
	}
	c := &Contract{
		ID: id, TenantID: tenantID, ContractorID: contractorID, SeasonID: seasonID,
		CreatedAt: now.UTC(),
	}
	if err := c.Update(contractNo, title, status, startsOn, endsOn, valueAmount, currency, scopeSummary, now); err != nil {
		return nil, err
	}
	return c, nil
}

// Update replaces the editable fields of the contract.
func (c *Contract) Update(
	contractNo, title, status string,
	startsOn, endsOn time.Time,
	valueAmount int64, currency, scopeSummary string,
	now time.Time,
) error {
	fields := map[string]string{}
	contractNo = strings.TrimSpace(contractNo)
	title = strings.TrimSpace(title)
	status = strings.TrimSpace(status)
	if status == "" {
		status = ContractDraft
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = "SAR"
	}
	scopeSummary = strings.TrimSpace(scopeSummary)

	if n := utf8.RuneCountInString(contractNo); n < 1 || n > 80 {
		fields["contract_no"] = "must be between 1 and 80 characters"
	}
	if n := utf8.RuneCountInString(title); n < 1 || n > 200 {
		fields["title"] = "must be between 1 and 200 characters"
	}
	if !slices.Contains(ContractStatuses, status) {
		fields["status"] = "must be draft, active, expired or terminated"
	}
	if startsOn.IsZero() {
		fields["starts_on"] = "required"
	}
	if endsOn.IsZero() {
		fields["ends_on"] = "required"
	}
	if !startsOn.IsZero() && !endsOn.IsZero() && endsOn.Before(startsOn) {
		fields["ends_on"] = "must be on or after starts_on"
	}
	if valueAmount < 0 {
		fields["value_amount"] = "must be non-negative"
	}
	if len(currency) != 3 {
		fields["currency"] = "must be a 3-letter ISO code"
	}
	checkLen(fields, "scope_summary", scopeSummary, 2000)
	if len(fields) > 0 {
		return ErrContractInvalid.WithFields(fields)
	}
	c.ContractNo = contractNo
	c.Title = title
	c.Status = status
	c.StartsOn = dayUTC(startsOn)
	c.EndsOn = dayUTC(endsOn)
	c.ValueAmount = valueAmount
	c.Currency = currency
	c.ScopeSummary = scopeSummary
	c.UpdatedAt = now.UTC()
	return nil
}

func dayUTC(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

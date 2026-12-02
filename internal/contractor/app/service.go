package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	entityProfile  = "contractor_profile"
	entityContract = "contractor_contract"
	entityDocument = "contractor_document"
	entityMember   = "contractor_member"
)

// Service orchestrates contractor profiles, contracts, documents, portfolio,
// KPIs, and the contractor portal.
type Service struct {
	tx          Transactor
	contractors ContractorReader
	profiles    ProfileStore
	contracts   ContractStore
	documents   DocumentStore
	members     MemberStore
	analytics   AnalyticsReader
	objects     ObjectGuard
	log         audit.Recorder
	now         func() time.Time
	newID       func() (uuid.UUID, error)
}

type Deps struct {
	Tx          Transactor
	Contractors ContractorReader
	Profiles    ProfileStore
	Contracts   ContractStore
	Documents   DocumentStore
	Members     MemberStore
	Analytics   AnalyticsReader
	Objects     ObjectGuard
	Log         audit.Recorder
	Now         func() time.Time
}

func NewService(d Deps) *Service {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		tx: d.Tx, contractors: d.Contractors, profiles: d.Profiles,
		contracts: d.Contracts, documents: d.Documents, members: d.Members,
		analytics: d.Analytics, objects: d.Objects, log: d.Log,
		now: now, newID: uuid.NewV7,
	}
}

// --- Profile ---

type UpsertProfileCommand struct {
	LegalName      string
	RegistrationNo string
	TaxID          string
	ContactName    string
	ContactEmail   string
	ContactPhone   string
	Address        string
	Notes          string
}

func (s *Service) GetProfile(ctx context.Context, contractorID uuid.UUID) (domain.Profile, error) {
	actor, err := caller(ctx)
	if err != nil {
		return domain.Profile{}, err
	}
	var out domain.Profile
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		p, found, err := s.profiles.Load(ctx, contractorID)
		if err != nil {
			return err
		}
		if !found {
			out = domain.Profile{TenantID: actor.TenantID, ContractorID: contractorID}
			return nil
		}
		out = p
		return nil
	})
	return out, err
}

func (s *Service) UpsertProfile(ctx context.Context, contractorID uuid.UUID, cmd UpsertProfileCommand) (domain.Profile, error) {
	actor, err := requireManager(ctx)
	if err != nil {
		return domain.Profile{}, err
	}
	now := s.now().UTC()
	p, err := domain.NewProfile(
		actor.TenantID, contractorID,
		cmd.LegalName, cmd.RegistrationNo, cmd.TaxID,
		cmd.ContactName, cmd.ContactEmail, cmd.ContactPhone,
		cmd.Address, cmd.Notes, now,
	)
	if err != nil {
		return domain.Profile{}, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		if err := s.profiles.Save(ctx, p); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityProfile + ".updated", EntityType: entityProfile, EntityID: contractorID,
				After: map[string]any{"legal_name": p.LegalName, "registration_no": p.RegistrationNo},
			})
		}
		return nil
	})
	return p, err
}

// --- Contracts ---

type ContractCommand struct {
	SeasonID     uuid.UUID
	ContractNo   string
	Title        string
	Status       string
	StartsOn     time.Time
	EndsOn       time.Time
	ValueAmount  int64
	Currency     string
	ScopeSummary string
}

func (s *Service) CreateContract(ctx context.Context, contractorID uuid.UUID, cmd ContractCommand) (*domain.Contract, error) {
	actor, err := requireManager(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	c, err := domain.NewContract(
		id, actor.TenantID, contractorID, cmd.SeasonID,
		cmd.ContractNo, cmd.Title, cmd.Status, cmd.StartsOn, cmd.EndsOn,
		cmd.ValueAmount, cmd.Currency, cmd.ScopeSummary, now,
	)
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		if err := s.contracts.Insert(ctx, c); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityContract + ".created", EntityType: entityContract, EntityID: c.ID,
				After: map[string]any{"contractor_id": contractorID, "contract_no": c.ContractNo, "status": c.Status},
			})
		}
		return nil
	})
	return c, err
}

func (s *Service) UpdateContract(ctx context.Context, contractorID, contractID uuid.UUID, cmd ContractCommand) (*domain.Contract, error) {
	actor, err := requireManager(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var out *domain.Contract
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		c, err := s.contracts.FindByID(ctx, contractorID, contractID)
		if err != nil {
			return err
		}
		before := c.Status
		if err := c.Update(
			cmd.ContractNo, cmd.Title, cmd.Status, cmd.StartsOn, cmd.EndsOn,
			cmd.ValueAmount, cmd.Currency, cmd.ScopeSummary, now,
		); err != nil {
			return err
		}
		if err := s.contracts.Update(ctx, c); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityContract + ".updated", EntityType: entityContract, EntityID: c.ID,
				Before: map[string]any{"status": before},
				After:  map[string]any{"status": c.Status, "contract_no": c.ContractNo},
			})
		}
		out = c
		return nil
	})
	return out, err
}

func (s *Service) ListContracts(ctx context.Context, contractorID uuid.UUID) ([]*domain.Contract, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Contract
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.contracts.List(ctx, contractorID)
		return err
	})
	return out, err
}

func (s *Service) DeleteContract(ctx context.Context, contractorID, contractID uuid.UUID) error {
	actor, err := requireManager(ctx)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.contracts.Delete(ctx, contractorID, contractID); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityContract + ".deleted", EntityType: entityContract, EntityID: contractID,
			})
		}
		return nil
	})
}

// --- Documents ---

type AddDocumentCommand struct {
	Kind        string
	Title       string
	ObjectKey   string
	ContentType string
	ExpiresOn   *time.Time
}

func (s *Service) AddDocument(ctx context.Context, contractorID uuid.UUID, cmd AddDocumentCommand) (*domain.Document, error) {
	actor, err := requireManager(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	doc, err := domain.NewDocument(
		id, actor.TenantID, contractorID, actor.UserID,
		cmd.Kind, cmd.Title, cmd.ObjectKey, cmd.ContentType, cmd.ExpiresOn, now,
	)
	if err != nil {
		return nil, err
	}
	if s.objects != nil {
		if err := s.objects.EnsureUploaded(ctx, actor.TenantID, doc.ObjectKey); err != nil {
			return nil, err
		}
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		if err := s.documents.Insert(ctx, doc); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityDocument + ".added", EntityType: entityDocument, EntityID: doc.ID,
				After: map[string]any{"contractor_id": contractorID, "kind": doc.Kind, "title": doc.Title},
			})
		}
		return nil
	})
	return doc, err
}

func (s *Service) ListDocuments(ctx context.Context, contractorID uuid.UUID) ([]*domain.Document, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Document
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.documents.List(ctx, contractorID)
		return err
	})
	return out, err
}

func (s *Service) DeleteDocument(ctx context.Context, contractorID, docID uuid.UUID) error {
	actor, err := requireManager(ctx)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.documents.Delete(ctx, contractorID, docID); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityDocument + ".deleted", EntityType: entityDocument, EntityID: docID,
			})
		}
		return nil
	})
}

// --- Portal Members ---

func (s *Service) AddMember(ctx context.Context, contractorID, userID uuid.UUID) error {
	actor, err := requireManager(ctx)
	if err != nil {
		return err
	}
	if userID == uuid.Nil {
		return domain.ErrMemberInvalid.WithFields(map[string]string{"user_id": "required"})
	}
	now := s.now().UTC()
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		if err := s.members.Add(ctx, actor.TenantID, contractorID, userID, now); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityMember + ".added", EntityType: entityMember, EntityID: contractorID,
				After: map[string]any{"user_id": userID},
			})
		}
		return nil
	})
}

func (s *Service) RemoveMember(ctx context.Context, contractorID, userID uuid.UUID) error {
	actor, err := requireManager(ctx)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.members.Remove(ctx, contractorID, userID); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityMember + ".removed", EntityType: entityMember, EntityID: contractorID,
				Before: map[string]any{"user_id": userID},
			})
		}
		return nil
	})
}

func (s *Service) ListMembers(ctx context.Context, contractorID uuid.UUID) ([]domain.Member, error) {
	actor, err := requireManager(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Member
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.members.ListByContractor(ctx, contractorID)
		return err
	})
	return out, err
}

// --- Portfolio & KPI ---

func (s *Service) Portfolio(ctx context.Context, contractorID uuid.UUID) ([]domain.PortfolioItem, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.PortfolioItem
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.analytics.Portfolio(ctx, contractorID)
		return err
	})
	return out, err
}

func (s *Service) KPI(ctx context.Context, contractorID uuid.UUID) (domain.KPI, error) {
	actor, err := caller(ctx)
	if err != nil {
		return domain.KPI{}, err
	}
	now := s.now().UTC()
	var out domain.KPI
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.analytics.KPI(ctx, contractorID, now)
		return err
	})
	return out, err
}

// --- Contractor Portal ---

// PortalMe returns every contractor the signed-in user belongs to, with its
// profile and KPI snapshot.
func (s *Service) PortalMe(ctx context.Context) ([]domain.PortalSummary, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.ContractorSelfRead) {
		return nil, apperr.Forbidden("forbidden", "Missing permission contractor.self.read.")
	}
	now := s.now().UTC()
	var out []domain.PortalSummary
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		linked, err := s.members.ListContractorsForUser(ctx, actor.UserID)
		if err != nil {
			return err
		}
		for _, c := range linked {
			p, found, err := s.profiles.Load(ctx, c.ID)
			if err != nil {
				return err
			}
			if !found {
				p = domain.Profile{TenantID: actor.TenantID, ContractorID: c.ID}
			}
			kpi, err := s.analytics.KPI(ctx, c.ID, now)
			if err != nil {
				return err
			}
			out = append(out, domain.PortalSummary{
				ContractorID: c.ID, ContractorName: c.Name, Status: c.Status,
				Profile: p, KPI: kpi,
			})
		}
		return nil
	})
	return out, err
}

// PortalIssues lists QMS issues belonging to a contractor's assigned tents/components.
func (s *Service) PortalIssues(ctx context.Context, contractorID uuid.UUID, status string, limit int) ([]domain.PortalIssue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.ContractorSelfRead) && !actor.CanIn(authz.TopologyManage, scope.Path{}) {
		return nil, apperr.Forbidden("forbidden", "Missing permission contractor.self.read.")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []domain.PortalIssue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.analytics.PortalIssues(ctx, contractorID, status, limit)
		return err
	})
	return out, err
}

// --- auth helpers ---

func caller(ctx context.Context) (authz.Principal, error) {
	p, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("unauthenticated", "Authentication is required.")
	}
	return p, nil
}

func requireManager(ctx context.Context) (authz.Principal, error) {
	p, err := caller(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	if !p.CanIn(authz.TopologyManage, scope.Path{}) {
		return authz.Principal{}, apperr.Forbidden("forbidden", "Company-wide topology.manage permission is required.")
	}
	return p, nil
}

// requireReadable allows company-wide managers, or a portal member of contractorID.
func (s *Service) requireReadable(ctx context.Context, actor authz.Principal, contractorID uuid.UUID) error {
	if actor.CanIn(authz.TopologyManage, scope.Path{}) || actor.Can(authz.QMSIssueReadSubtree) {
		return nil
	}
	if !actor.Can(authz.ContractorSelfRead) {
		return domain.ErrPortalForbidden
	}
	ok, err := s.members.IsMember(ctx, contractorID, actor.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrPortalForbidden
	}
	return nil
}

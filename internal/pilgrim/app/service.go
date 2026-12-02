package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

const defaultSessionTTL = 24 * time.Hour

type Deps struct {
	Tx         Transactor
	QR         QRResolver
	Sessions   SessionStore
	Guides     GuideStore
	Requests   RequestStore
	Outbox     OutboxWriter
	Log        audit.Recorder
	SessionTTL time.Duration
	Now        func() time.Time
}

type Service struct {
	tx         Transactor
	qr         QRResolver
	sessions   SessionStore
	guides     GuideStore
	requests   RequestStore
	outbox     OutboxWriter
	log        audit.Recorder
	sessionTTL time.Duration
	now        func() time.Time
}

func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.SessionTTL <= 0 {
		d.SessionTTL = defaultSessionTTL
	}
	return &Service{
		tx:         d.Tx,
		qr:         d.QR,
		sessions:   d.Sessions,
		guides:     d.Guides,
		requests:   d.Requests,
		outbox:     d.Outbox,
		log:        d.Log,
		sessionTTL: d.SessionTTL,
		now:        d.Now,
	}
}

// StartSession exchanges a tent_sofa or tent_entry QR token for an opaque sofa_session_token.
func (s *Service) StartSession(ctx context.Context, qrToken string) (string, *domain.Session, error) {
	qrToken = strings.TrimSpace(qrToken)
	if qrToken == "" {
		return "", nil, domain.ErrQRNotPilgrim
	}
	info, err := s.qr.ResolveQR(ctx, qrToken)
	if err != nil {
		return "", nil, err
	}
	if info == nil || (info.Purpose != "tent_sofa" && info.Purpose != "tent_entry") || info.TentID == uuid.Nil {
		return "", nil, domain.ErrQRNotPilgrim
	}

	rawToken, err := generateToken()
	if err != nil {
		return "", nil, err
	}
	now := s.now().UTC()
	sess := &domain.Session{
		ID:        uuid.New(),
		TenantID:  info.TenantID,
		QRLabelID: info.LabelID,
		Path:      info.Path,
		TentID:    info.TentID,
		PlaceCode: info.PlaceCode,
		ExpiresAt: now.Add(s.sessionTTL),
	}

	if err := s.tx.WithinTenantTx(ctx, info.TenantID, func(ctx context.Context) error {
		return s.sessions.InsertSession(ctx, sess, hashToken(rawToken), now)
	}); err != nil {
		return "", nil, err
	}
	return rawToken, sess, nil
}

func (s *Service) ListGuidesForSession(ctx context.Context, rawToken, locale string) ([]*domain.Guide, *domain.Session, error) {
	sess, err := s.resolveSession(ctx, rawToken)
	if err != nil {
		return nil, nil, err
	}
	var campID *uuid.UUID
	if sess.Path.CampID != uuid.Nil {
		c := sess.Path.CampID
		campID = &c
	}
	var guides []*domain.Guide
	err = s.tx.WithinTenantTx(ctx, sess.TenantID, func(ctx context.Context) error {
		_ = s.sessions.TouchSession(ctx, sess.ID, s.now().UTC())
		var err error
		guides, err = s.guides.ListGuides(ctx, campID, strings.ToLower(strings.TrimSpace(locale)), true)
		return err
	})
	return guides, sess, err
}

func (s *Service) CreateRequestForSession(ctx context.Context, rawToken, category, note string) (*domain.Request, error) {
	sess, err := s.resolveSession(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	req, err := domain.NewRequest(uuid.New(), sess, category, note, now)
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, sess.TenantID, func(ctx context.Context) error {
		_ = s.sessions.TouchSession(ctx, sess.ID, now)
		if err := s.requests.InsertRequest(ctx, req); err != nil {
			return err
		}
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, sess.TenantID, "pilgrim.request.created", map[string]any{
				"request_id": req.ID.String(),
				"tent_id":    req.TentID.String(),
				"place_code": req.PlaceCode,
				"category":   req.Category,
			}, now)
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.System(),
				Action: "pilgrim_request.created", EntityType: "pilgrim_request", EntityID: req.ID,
				After: map[string]any{"category": req.Category, "place_code": req.PlaceCode},
			})
		}
		return nil
	})
	return req, err
}

func (s *Service) ListRequestsForSession(ctx context.Context, rawToken string) ([]*domain.Request, error) {
	sess, err := s.resolveSession(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	var out []*domain.Request
	err = s.tx.WithinTenantTx(ctx, sess.TenantID, func(ctx context.Context) error {
		var err error
		out, err = s.requests.ListRequestsBySession(ctx, sess.ID)
		return err
	})
	return out, err
}

// --- Staff Guide Management ---

type GuideCommand struct {
	CampID    *uuid.UUID
	Category  string
	Locale    string
	Title     string
	Body      string
	SortOrder int
	Active    bool
}

func (s *Service) CreateGuide(ctx context.Context, cmd GuideCommand) (*domain.Guide, error) {
	actor, err := requireGuideManager(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	g, err := domain.NewGuide(uuid.New(), actor.TenantID, actor.UserID, cmd.CampID, cmd.Category, cmd.Locale, cmd.Title, cmd.Body, cmd.SortOrder, now)
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.guides.InsertGuide(ctx, g); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "pilgrim_guide.created", EntityType: "pilgrim_guide", EntityID: g.ID,
				After: map[string]any{"category": g.Category, "locale": g.Locale, "title": g.Title},
			})
		}
		return nil
	})
	return g, err
}

func (s *Service) UpdateGuide(ctx context.Context, id uuid.UUID, cmd GuideCommand) (*domain.Guide, error) {
	actor, err := requireGuideManager(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var out *domain.Guide
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		g, err := s.guides.FindGuide(ctx, id)
		if err != nil {
			return err
		}
		if err := g.Update(cmd.Category, cmd.Locale, cmd.Title, cmd.Body, cmd.SortOrder, cmd.Active, now); err != nil {
			return err
		}
		if err := s.guides.UpdateGuide(ctx, g); err != nil {
			return err
		}
		out = g
		return nil
	})
	return out, err
}

func (s *Service) DeleteGuide(ctx context.Context, id uuid.UUID) error {
	actor, err := requireGuideManager(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		return s.guides.DeleteGuide(ctx, id)
	})
}

func (s *Service) ListGuides(ctx context.Context, campID *uuid.UUID, locale string) ([]*domain.Guide, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Guide
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		out, err = s.guides.ListGuides(ctx, campID, strings.ToLower(strings.TrimSpace(locale)), false)
		return err
	})
	return out, err
}

// --- Staff Request Handling ---

func (s *Service) ListStaffRequests(ctx context.Context, status string, limit int) ([]*domain.Request, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueReadSubtree) && !actor.Can(authz.TopologyManage) {
		return nil, domain.ErrForbidden
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !domain.ValidRequestStatus(status) {
		return nil, domain.ErrRequestInvalid.WithFields(map[string]string{"status": "must be open, in_progress, fulfilled or cancelled"})
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []*domain.Request
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		list, err := s.requests.ListRequests(ctx, status, limit)
		if err != nil {
			return err
		}
		for _, r := range list {
			if actor.CanIn(authz.TopologyManage, r.Path) || actor.CanIn(authz.QMSIssueReadSubtree, r.Path) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

func (s *Service) UpdateRequestStatus(ctx context.Context, id uuid.UUID, action, resolutionNote string) (*domain.Request, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueReadSubtree) && !actor.Can(authz.TopologyManage) {
		return nil, domain.ErrForbidden
	}
	action = strings.ToLower(strings.TrimSpace(action))
	now := s.now().UTC()
	var out *domain.Request
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		r, err := s.requests.FindRequest(ctx, id)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.TopologyManage, r.Path) && !actor.CanIn(authz.QMSIssueReadSubtree, r.Path) {
			return domain.ErrForbidden
		}
		switch action {
		case "start":
			err = r.Start(actor.UserID, now)
		case "fulfill":
			err = r.Fulfill(actor.UserID, resolutionNote, now)
		case "cancel":
			err = r.Cancel(actor.UserID, resolutionNote, now)
		default:
			return domain.ErrRequestInvalid.WithFields(map[string]string{"action": "must be start, fulfill or cancel"})
		}
		if err != nil {
			return err
		}
		if err := s.requests.UpdateRequest(ctx, r); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "pilgrim_request." + r.Status, EntityType: "pilgrim_request", EntityID: r.ID,
				After: map[string]any{"status": r.Status, "resolution_note": r.ResolutionNote},
			})
		}
		out = r
		return nil
	})
	return out, err
}

func (s *Service) resolveSession(ctx context.Context, rawToken string) (*domain.Session, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, domain.ErrSessionInvalid
	}
	sess, err := s.sessions.ResolveSession(ctx, hashToken(rawToken))
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, domain.ErrSessionInvalid
	}
	return sess, nil
}

func caller(ctx context.Context) (authz.Principal, error) {
	p, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("unauthenticated", "Authentication is required.")
	}
	return p, nil
}

func requireGuideManager(ctx context.Context) (authz.Principal, error) {
	p, err := caller(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	if !p.Can(authz.TopologyManage) && !p.Can(authz.AnnouncementPublish) {
		return authz.Principal{}, domain.ErrForbidden
	}
	return p, nil
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

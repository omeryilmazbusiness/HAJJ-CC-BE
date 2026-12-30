package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

// ssoFlowTTL is how long a person may take at the provider.
const ssoFlowTTL = 10 * time.Minute

// maxClientSecret bounds what is encrypted and stored.
const maxClientSecret = 1000

type (
	// SSOStore keeps settings, links between accounts and running sign-ins.
	SSOStore interface {
		// FindSettings returns nil when the company has none.
		FindSettings(ctx context.Context) (*domain.SSOSettings, error)
		SaveSettings(ctx context.Context, s *domain.SSOSettings) error

		// InsertFlow also clears away what has expired.
		InsertFlow(ctx context.Context, f domain.SSOFlow, now time.Time) error
		// TakeFlow returns the flow and removes it: it works once. It returns
		// domain.ErrSSOFailed for an unknown one.
		TakeFlow(ctx context.Context, hash domain.TokenHash) (domain.SSOFlow, error)

		// FindLinked returns the user of an account at the provider, or uuid.Nil.
		FindLinked(ctx context.Context, issuer, subject string) (uuid.UUID, error)
		// Link reports false when the user belongs to another account already.
		Link(ctx context.Context, tenantID, userID uuid.UUID, issuer, subject string, now time.Time) (bool, error)
		// Unlink forgets the accounts of the user.
		Unlink(ctx context.Context, userID uuid.UUID) error
	}

	// SSOClient is how this product is known to a provider.
	SSOClient struct {
		Issuer      string
		ClientID    string
		Secret      string
		RedirectURI string
	}
	// SSOAuthorization is what the way to the provider is made of.
	SSOAuthorization struct {
		State    string
		Nonce    string
		Verifier string
		// Domain is a hint: whose accounts the provider should offer.
		Domain string
	}
	// SSOGateway talks to identity providers.
	SSOGateway interface {
		// Check returns domain.ErrSSOUnreachable, domain.ErrSSOClientRefused,
		// or nil when nothing speaks against the client.
		Check(ctx context.Context, c SSOClient) error
		AuthorizationURL(ctx context.Context, c SSOClient, a SSOAuthorization) (string, error)
		// Exchange redeems the code and returns the checked claims.
		Exchange(ctx context.Context, c SSOClient, a SSOAuthorization, code string) (domain.SSOClaims, error)
	}
	// SecretBox encrypts what must not be readable in the database.
	SecretBox interface {
		Seal(plain, owner string) ([]byte, error)
		Open(sealed []byte, owner string) (string, error)
	}
	ssoUsers interface {
		loginUsers
		LockByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
		ListGrants(ctx context.Context, userIDs ...uuid.UUID) ([]RoleGrant, error)
	}
)

// SSODeps is what company sign-in needs.
type SSODeps struct {
	Tx      Transactor
	Store   SSOStore
	Users   ssoUsers
	Login   *Login
	Gateway SSOGateway
	// Box is nil on a deployment without a key for secrets.
	Box SecretBox
	// RedirectURI returns where the provider sends the people of a company
	// back to, or "" when the address of the web app is not known.
	RedirectURI func(slug string) string
	// AllowInsecure admits providers without TLS. For tests only.
	AllowInsecure bool
	Audit         audit.Recorder
	Log           *slog.Logger
	Now           func() time.Time
}

// SSO signs people in with the account of their company.
type SSO struct{ SSODeps }

func NewSSO(deps SSODeps) *SSO { return &SSO{deps} }

// SSOView is what a manager sees of the settings. The secret is not part of it.
type SSOView struct {
	// Available is false when this deployment cannot offer company sign-in.
	Available   bool
	RedirectURI string
	// Settings is nil until somebody has saved them.
	Settings *domain.SSOSettings
}

func (uc *SSO) available(slug string) bool { return uc.Box != nil && uc.RedirectURI(slug) != "" }

// manager returns the caller if they manage the accounts of the whole company.
func (uc *SSO) manager(ctx context.Context) (authz.Principal, tenantctx.Tenant, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return actor, tenantctx.Tenant{}, err
	}
	tenant, err := currentTenant(ctx)
	if err != nil {
		return actor, tenant, err
	}
	if !actor.CanIn(authz.UserProvisionChild, scope.Path{}) {
		return actor, tenant, scope.ErrOutOfScope
	}
	return actor, tenant, nil
}

func (uc *SSO) settings(ctx context.Context, tenantID uuid.UUID) (s *domain.SSOSettings, err error) {
	err = uc.Tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		s, err = uc.Store.FindSettings(ctx)
		return err
	})
	return s, err
}

// View returns the settings to a manager.
func (uc *SSO) View(ctx context.Context) (SSOView, error) {
	_, tenant, err := uc.manager(ctx)
	if err != nil {
		return SSOView{}, err
	}
	s, err := uc.settings(ctx, tenant.ID)
	return SSOView{Available: uc.available(tenant.Slug), RedirectURI: uc.RedirectURI(tenant.Slug), Settings: s}, err
}

// SaveSSOCommand replaces the settings. An empty Secret keeps the stored one.
type SaveSSOCommand struct {
	domain.SSOInput
	Secret string
}

// Save checks the settings with the provider before it stores them.
func (uc *SSO) Save(ctx context.Context, cmd SaveSSOCommand) (SSOView, error) {
	actor, tenant, err := uc.manager(ctx)
	if err != nil {
		return SSOView{}, err
	}
	if !uc.available(tenant.Slug) {
		return SSOView{}, domain.ErrSSOUnavailable
	}
	cmd.Insecure = uc.AllowInsecure
	next, err := domain.NewSSOSettings(tenant.ID, cmd.SSOInput)
	if err != nil {
		return SSOView{}, err
	}
	before, err := uc.settings(ctx, tenant.ID)
	if err != nil {
		return SSOView{}, err
	}
	secret := strings.TrimSpace(cmd.Secret)
	switch {
	case len(secret) > maxClientSecret:
		return SSOView{}, domain.ErrSSOInvalid.WithFields(map[string]string{"client_secret": "is too long"})
	case secret != "":
	// The stored secret goes only to the provider and client it was entered
	// for: otherwise a new address would be a way to read it.
	case before == nil || before.Issuer != next.Issuer || before.ClientID != next.ClientID:
		return SSOView{}, domain.ErrSSOInvalid.WithFields(map[string]string{"client_secret": "is required"})
	default:
		if secret, err = uc.Box.Open(before.SealedSecret, tenant.ID.String()); err != nil {
			uc.Log.WarnContext(ctx, "the stored client secret cannot be read", slog.String("error", err.Error()))
			return SSOView{}, domain.ErrSSOInvalid.WithFields(map[string]string{"client_secret": "is required"})
		}
	}
	// Switching it off must work when the provider does not.
	if next.Enabled {
		if err := uc.Gateway.Check(ctx, uc.client(tenant.Slug, next, secret)); err != nil {
			return SSOView{}, err
		}
	}
	if next.SealedSecret, err = uc.Box.Seal(secret, tenant.ID.String()); err != nil {
		return SSOView{}, fmt.Errorf("encrypt client secret: %w", err)
	}
	next.UpdatedBy, next.UpdatedAt = actor.UserID, uc.Now().UTC().Truncate(time.Microsecond)
	err = uc.Tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		if err := uc.Store.SaveSettings(ctx, next); err != nil {
			return err
		}
		return uc.Audit.Record(ctx, audit.Entry{
			At: next.UpdatedAt, Actor: audit.User(actor.UserID), Action: actionSSOChanged,
			EntityType: "company", EntityID: tenant.ID, Before: ssoRecord(before), After: ssoRecord(next),
			Details: map[string]any{"secret_replaced": strings.TrimSpace(cmd.Secret) != ""},
		})
	})
	if err != nil {
		return SSOView{}, err
	}
	return SSOView{Available: true, RedirectURI: uc.RedirectURI(tenant.Slug), Settings: next}, nil
}

func ssoRecord(s *domain.SSOSettings) map[string]any {
	if s == nil {
		return nil
	}
	return map[string]any{"provider": string(s.Provider), "issuer": s.Issuer, "client_id": s.ClientID, "domains": s.Domains, "enabled": s.Enabled}
}

func (uc *SSO) client(slug string, s *domain.SSOSettings, secret string) SSOClient {
	return SSOClient{Issuer: s.Issuer, ClientID: s.ClientID, Secret: secret, RedirectURI: uc.RedirectURI(slug)}
}

// Offered returns the provider the sign-in page should offer, or "".
func (uc *SSO) Offered(ctx context.Context) (domain.SSOProvider, error) {
	tenant, err := currentTenant(ctx)
	if err != nil || !uc.available(tenant.Slug) {
		return "", err
	}
	s, err := uc.settings(ctx, tenant.ID)
	if err != nil || s == nil || !s.Enabled {
		return "", err
	}
	return s.Provider, nil
}

// enabled returns the settings and the client, or domain.ErrSSODisabled.
func (uc *SSO) enabled(ctx context.Context, tenant tenantctx.Tenant) (*domain.SSOSettings, SSOClient, error) {
	if !uc.available(tenant.Slug) {
		return nil, SSOClient{}, domain.ErrSSODisabled
	}
	s, err := uc.settings(ctx, tenant.ID)
	if err != nil {
		return nil, SSOClient{}, err
	}
	if s == nil || !s.Enabled {
		return nil, SSOClient{}, domain.ErrSSODisabled
	}
	secret, err := uc.Box.Open(s.SealedSecret, tenant.ID.String())
	if err != nil {
		return nil, SSOClient{}, fmt.Errorf("read the client secret: %w", err)
	}
	return s, uc.client(tenant.Slug, s, secret), nil
}

// SSOStart is what a browser needs to go to the provider.
type SSOStart struct {
	AuthorizationURL string
	// State comes back in the address; the browser compares it.
	State string
	// Token stays in the browser and is never part of an address.
	Token string
}

// Start begins a sign-in.
func (uc *SSO) Start(ctx context.Context, remember bool) (SSOStart, error) {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return SSOStart{}, err
	}
	s, client, err := uc.enabled(ctx, tenant)
	if err != nil {
		return SSOStart{}, err
	}
	var secrets [4]string
	for i := range secrets {
		if secrets[i], err = newResetToken(); err != nil {
			return SSOStart{}, err
		}
	}
	token, auth := secrets[0], SSOAuthorization{State: secrets[1], Nonce: secrets[2], Verifier: secrets[3], Domain: s.Domains[0]}
	address, err := uc.Gateway.AuthorizationURL(ctx, client, auth)
	if err != nil {
		uc.Log.ErrorContext(ctx, "company sign-in: the provider does not answer", slog.String("issuer", s.Issuer), slog.String("error", err.Error()))
		return SSOStart{}, domain.ErrSSOFailed
	}
	now := uc.Now()
	err = uc.Tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		return uc.Store.InsertFlow(ctx, domain.SSOFlow{
			TenantID: tenant.ID, TokenHash: sha256.Sum256([]byte(token)), Issuer: s.Issuer,
			State: auth.State, Nonce: auth.Nonce, Verifier: auth.Verifier, Remember: remember, ExpiresAt: now.Add(ssoFlowTTL),
		}, now)
	})
	if err != nil {
		return SSOStart{}, err
	}
	return SSOStart{AuthorizationURL: address, State: auth.State, Token: token}, nil
}

// FinishSSOCommand is what the browser brings back from the provider.
type FinishSSOCommand struct {
	Token      string
	State      string
	Code       string
	DeviceName string
}

// Finish opens a session for the person the provider vouches for. Nobody gets
// an account this way: it has to exist, with its role and place.
func (uc *SSO) Finish(ctx context.Context, cmd FinishSSOCommand) (Tokens, error) {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return Tokens{}, err
	}
	var flow domain.SSOFlow
	err = uc.Tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		flow, err = uc.Store.TakeFlow(ctx, sha256.Sum256([]byte(cmd.Token)))
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	if cmd.Code == "" || !uc.Now().Before(flow.ExpiresAt) || subtle.ConstantTimeCompare([]byte(cmd.State), []byte(flow.State)) != 1 {
		return Tokens{}, domain.ErrSSOFailed
	}
	s, client, err := uc.enabled(ctx, tenant)
	if err != nil {
		return Tokens{}, err
	}
	if s.Issuer != flow.Issuer {
		return Tokens{}, domain.ErrSSOFailed
	}
	claims, err := uc.Gateway.Exchange(ctx, client, SSOAuthorization{State: flow.State, Nonce: flow.Nonce, Verifier: flow.Verifier}, cmd.Code)
	if err != nil {
		uc.Log.WarnContext(ctx, "company sign-in was not completed", slog.String("issuer", s.Issuer), slog.String("error", err.Error()))
		return Tokens{}, domain.ErrSSOFailed
	}
	return uc.signIn(ctx, tenant, s, claims, flow.Remember, cmd.DeviceName)
}

func (uc *SSO) signIn(ctx context.Context, tenant tenantctx.Tenant, s *domain.SSOSettings, claims domain.SSOClaims, remember bool, device string) (Tokens, error) {
	addresses := s.Addresses(claims)
	if claims.Subject == "" || len(addresses) == 0 {
		return Tokens{}, domain.ErrSSOAccountUnknown
	}
	var tokens Tokens
	// As in Login: a refusal is audited, so it must not roll back.
	var refused error
	err := uc.Tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		now := uc.Now()
		user, linked, err := uc.find(ctx, s.Issuer, claims.Subject, addresses)
		if err != nil {
			return err
		}
		if user == nil {
			refused = domain.ErrSSOAccountUnknown
			return nil
		}
		refuse := func(why error, reason string) error {
			refused = why
			return uc.Login.recordFailure(ctx, user, now, reason, false)
		}
		if user.Status() == domain.UserDisabled {
			return refuse(domain.ErrSSOAccountUnknown, "disabled")
		}
		grants, err := uc.Users.ListGrants(ctx, user.ID())
		if err != nil {
			return err
		}
		if domain.HoldsFullAccess(grants) {
			return refuse(domain.ErrSSOAdminRefused, "sso_administrator")
		}
		if !linked {
			ok, err := uc.Store.Link(ctx, tenant.ID, user.ID(), s.Issuer, claims.Subject, now)
			if err != nil {
				return err
			}
			if !ok {
				// The address was given to somebody else at the provider.
				return refuse(domain.ErrSSOAccountUnknown, "sso_other_account")
			}
			if err := uc.Audit.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(user.ID()), Action: actionSSOLinked, EntityType: entityUser, EntityID: user.ID(),
				Details: map[string]any{"issuer": s.Issuer},
			}); err != nil {
				return err
			}
		}
		if user.MustChangePassword() {
			// Whoever made the account knows this password, and its owner
			// does not need it. They can still choose one with "Forgot
			// password?".
			unknown, err := newResetToken()
			if err != nil {
				return err
			}
			hash, err := uc.Login.hasher.Hash(unknown)
			if err != nil {
				return fmt.Errorf("hash password: %w", err)
			}
			user.SetPassword(hash, now)
		}
		user.RecordLogin(now)
		if err := uc.Users.Update(ctx, user); err != nil {
			return err
		}
		tokens, err = uc.Login.openSession(ctx, user, LoginCommand{RememberDevice: remember, DeviceName: device}, "sso", now)
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	return tokens, refused
}

// find returns the user of the account at the provider and whether the two
// are linked already, or no user.
func (uc *SSO) find(ctx context.Context, issuer, subject string, addresses []string) (*domain.User, bool, error) {
	id, err := uc.Store.FindLinked(ctx, issuer, subject)
	if err != nil {
		return nil, false, err
	}
	if id != uuid.Nil {
		user, err := uc.Users.LockByID(ctx, id)
		return user, true, err
	}
	for _, email := range addresses {
		user, err := uc.Users.LockByIdentifier(ctx, domain.Identifier{Email: email})
		if errors.Is(err, domain.ErrUserNotFound) {
			continue
		}
		return user, false, err
	}
	return nil, false, nil
}

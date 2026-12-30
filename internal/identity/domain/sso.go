package domain

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var (
	ErrSSOInvalid = apperr.Invalid("sso_invalid", "The settings of the company sign-in are invalid.")
	// ErrSSOUnavailable means that this deployment cannot keep the secret of
	// a provider, or does not know its own address.
	ErrSSOUnavailable = apperr.Unavailable("sso_unavailable", "Company sign-in is not set up on this server.")
	ErrSSODisabled    = apperr.NotFound("sso_disabled", "This company does not use company sign-in.")
	// ErrSSOUnreachable and ErrSSOClientRefused are found when the settings
	// are saved, before anybody depends on them.
	ErrSSOUnreachable   = apperr.Invalid("sso_provider_unreachable", "No identity provider answers at this address.")
	ErrSSOClientRefused = apperr.Invalid("sso_client_refused", "The identity provider refused the client ID or the client secret.")

	// ErrSSOFailed covers everything that is wrong with the way back from the
	// provider: expired, repeated, started in another browser, or refused.
	ErrSSOFailed = apperr.Unauthenticated("sso_failed", "The company sign-in could not be completed. Start again.")
	// ErrSSOAccountUnknown may be told: the person has proved who they are.
	ErrSSOAccountUnknown = apperr.Forbidden("sso_account_unknown", "There is no account for this person.")
	// ErrSSOAdminRefused keeps the administrators out of reach of whoever
	// controls the identity provider, and a way in when the provider fails.
	ErrSSOAdminRefused = apperr.Forbidden("sso_admin_refused", "Administrators sign in with their password.")
)

// SSOProvider is a kind of identity provider.
type SSOProvider string

const (
	SSOMicrosoft SSOProvider = "microsoft" // Microsoft Entra ID
	SSOGoogle    SSOProvider = "google"    // Google Workspace
	SSOGeneric   SSOProvider = "oidc"      // any other OpenID Connect provider
)

const (
	googleIssuer    = "https://accounts.google.com"
	microsoftHost   = "login.microsoftonline.com"
	maxSSODomains   = 20
	maxSSOField     = 500
	microsoftPrefix = "https://" + microsoftHost + "/"
	microsoftSuffix = "/v2.0"
)

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// SSOSettings is how the people of one company sign in with their company
// account.
type SSOSettings struct {
	TenantID uuid.UUID
	Provider SSOProvider
	Issuer   string
	ClientID string
	// SealedSecret is the client secret, encrypted.
	SealedSecret []byte
	Domains      []string
	Enabled      bool
	UpdatedBy    uuid.UUID
	UpdatedAt    time.Time
}

// SSOInput is what a manager enters.
type SSOInput struct {
	Provider SSOProvider
	// DirectoryID names the company at Microsoft, Issuer the address of
	// another provider. Google needs neither.
	DirectoryID string
	Issuer      string
	ClientID    string
	Domains     []string
	Enabled     bool
	// Insecure admits providers without TLS. For tests only.
	Insecure bool
}

// NewSSOSettings validates in. All invalid fields are reported together.
func NewSSOSettings(tenantID uuid.UUID, in SSOInput) (*SSOSettings, error) {
	fields := map[string]string{}
	s := &SSOSettings{TenantID: tenantID, Provider: in.Provider, Enabled: in.Enabled, ClientID: strings.TrimSpace(in.ClientID)}
	switch in.Provider {
	case SSOGoogle:
		s.Issuer = googleIssuer
	case SSOMicrosoft:
		// The directory must be named: "common" and its like would let in the
		// people of every other company.
		id, err := uuid.Parse(strings.TrimSpace(in.DirectoryID))
		if err != nil || id == uuid.Nil {
			fields["directory_id"] = "must be the directory (tenant) ID of the company"
		}
		s.Issuer = microsoftPrefix + id.String() + microsoftSuffix
	case SSOGeneric:
		// The issuer is compared letter by letter with what the provider
		// says about itself, so it is not tidied up.
		s.Issuer = strings.TrimSpace(in.Issuer)
		if reason := checkIssuer(s.Issuer, in.Insecure); reason != "" {
			fields["issuer"] = reason
		}
	default:
		fields["provider"] = "must be microsoft, google or oidc"
	}
	if s.ClientID == "" || len(s.ClientID) > maxSSOField {
		fields["client_id"] = "is required"
	}
	for _, raw := range in.Domains {
		d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "@")
		if !domainPattern.MatchString(d) || len(d) > 253 {
			fields["domains"] = "must be domains such as company.com"
			break
		}
		if !slices.Contains(s.Domains, d) {
			s.Domains = append(s.Domains, d)
		}
	}
	if len(in.Domains) == 0 || len(in.Domains) > maxSSODomains {
		fields["domains"] = "must name between 1 and 20 domains"
	}
	if len(fields) > 0 {
		return nil, ErrSSOInvalid.WithFields(fields)
	}
	return s, nil
}

// issuerPattern takes scheme, host, port and path. A user name, a query or a
// fragment has no place in an issuer.
var issuerPattern = regexp.MustCompile(`^(https?)://([A-Za-z0-9.-]+)(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?$`)

func checkIssuer(issuer string, insecure bool) string {
	m := issuerPattern.FindStringSubmatch(issuer)
	if m == nil || len(issuer) > maxSSOField || (m[1] != "https" && !insecure) {
		return "must be an https:// address"
	}
	// Both serve many companies and need the checks of their own kind.
	switch strings.TrimSuffix(strings.ToLower(m[2]), ".") {
	case "accounts.google.com":
		return "choose Google as the provider"
	case microsoftHost:
		return "choose Microsoft as the provider"
	}
	return ""
}

// DirectoryID returns the company's ID at Microsoft, or "".
func (s *SSOSettings) DirectoryID() string {
	if s.Provider != SSOMicrosoft {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(s.Issuer, microsoftPrefix), microsoftSuffix)
}

// SSOClaims is what a provider has said about a person, after its signature
// was checked.
type SSOClaims struct {
	Subject string
	Email   string
	// EmailVerified is nil when the provider does not say.
	EmailVerified *bool
	// Username is what the person signs in with at the provider.
	Username string
	// HostedDomain names the company of a Google account.
	HostedDomain string
}

// Addresses returns the e-mail addresses that the claims prove, best first,
// or none if this person may not sign in.
func (s *SSOSettings) Addresses(c SSOClaims) []string {
	var candidates []string
	switch s.Provider {
	case SSOMicrosoft:
		// The directory is the company's own. Its user names carry a domain
		// that Microsoft has verified; the mail field can hold anything, so
		// it comes second. Microsoft does not send email_verified.
		candidates = []string{c.Username, c.Email}
	case SSOGoogle:
		// Google serves everybody: without the company of the account, a
		// private account that uses a company address would pass.
		if c.EmailVerified == nil || !*c.EmailVerified || !slices.Contains(s.Domains, strings.ToLower(c.HostedDomain)) {
			return nil
		}
		candidates = []string{c.Email}
	default:
		if c.EmailVerified == nil || !*c.EmailVerified {
			return nil
		}
		candidates = []string{c.Email}
	}
	var out []string
	for _, raw := range candidates {
		email, err := NormalizeEmail(raw)
		if err != nil || slices.Contains(out, email) {
			continue
		}
		if _, domain, _ := strings.Cut(email, "@"); slices.Contains(s.Domains, domain) {
			out = append(out, email)
		}
	}
	return out
}

// SSOFlow is a sign-in on its way to the provider and back.
type SSOFlow struct {
	TenantID uuid.UUID
	// TokenHash is the hash of the secret held by the browser that started it.
	TokenHash TokenHash
	Issuer    string
	State     string
	Nonce     string
	Verifier  string
	Remember  bool
	ExpiresAt time.Time
}

package domain

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

const directory = "72f988bf-86f1-41af-91ab-2d7cd011db47"

func TestSSOSettings(t *testing.T) {
	valid := SSOInput{Provider: SSOMicrosoft, DirectoryID: directory, ClientID: "client", Domains: []string{" @Emaar.example ", "emaar.example"}}
	s, err := NewSSOSettings(uuid.New(), valid)
	if err != nil {
		t.Fatal(err)
	}
	if s.Issuer != "https://login.microsoftonline.com/"+directory+"/v2.0" || s.DirectoryID() != directory || !slices.Equal(s.Domains, []string{"emaar.example"}) {
		t.Errorf("settings: %+v", s)
	}
	for name, c := range map[string]struct {
		change func(*SSOInput)
		field  string
	}{
		"a directory of everybody": {func(in *SSOInput) { in.DirectoryID = "common" }, "directory_id"},
		"no client":                {func(in *SSOInput) { in.ClientID = " " }, "client_id"},
		"no domain":                {func(in *SSOInput) { in.Domains = nil }, "domains"},
		"not a domain":             {func(in *SSOInput) { in.Domains = []string{"emaar"} }, "domains"},
		"unknown provider":         {func(in *SSOInput) { in.Provider = "saml" }, "provider"},
		"no TLS":                   {func(in *SSOInput) { in.Provider, in.Issuer = SSOGeneric, "http://id.emaar.example" }, "issuer"},
		"a query":                  {func(in *SSOInput) { in.Provider, in.Issuer = SSOGeneric, "https://id.emaar.example/?a=b" }, "issuer"},
		"a user name":              {func(in *SSOInput) { in.Provider, in.Issuer = SSOGeneric, "https://a@id.emaar.example" }, "issuer"},
		"Google as another":        {func(in *SSOInput) { in.Provider, in.Issuer = SSOGeneric, "https://Accounts.Google.com" }, "issuer"},
		"Microsoft as another": {func(in *SSOInput) {
			in.Provider, in.Issuer = SSOGeneric, "https://login.microsoftonline.com/common/v2.0"
		}, "issuer"},
	} {
		in := valid
		c.change(&in)
		_, err := NewSSOSettings(uuid.New(), in)
		var refused *apperr.Error
		if !errors.As(err, &refused) || refused.Code != "sso_invalid" || refused.Fields[c.field] == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOnlyProvenAddressesOfTheCompanyCount(t *testing.T) {
	yes, no := true, false
	for name, c := range map[string]struct {
		provider SSOProvider
		claims   SSOClaims
		want     []string
	}{
		"Microsoft, user name first":        {SSOMicrosoft, SSOClaims{Username: "Ali@Emaar.example", Email: "ali.y@emaar.example"}, []string{"ali@emaar.example", "ali.y@emaar.example"}},
		"Microsoft, guest of the directory": {SSOMicrosoft, SSOClaims{Username: "ali@other.example", Email: "ali@other.example"}, nil},
		"Google, the company's account":     {SSOGoogle, SSOClaims{Email: "ali@emaar.example", EmailVerified: &yes, HostedDomain: "emaar.example"}, []string{"ali@emaar.example"}},
		"Google, a private account":         {SSOGoogle, SSOClaims{Email: "ali@emaar.example", EmailVerified: &yes}, nil},
		"Google, not verified":              {SSOGoogle, SSOClaims{Email: "ali@emaar.example", EmailVerified: &no, HostedDomain: "emaar.example"}, nil},
		"another, verified":                 {SSOGeneric, SSOClaims{Email: "ali@emaar.example", EmailVerified: &yes, Username: "boss@emaar.example"}, []string{"ali@emaar.example"}},
		"another, says nothing":             {SSOGeneric, SSOClaims{Email: "ali@emaar.example"}, nil},
		"a longer domain":                   {SSOGeneric, SSOClaims{Email: "ali@emaar.example.evil.example", EmailVerified: &yes}, nil},
	} {
		s := &SSOSettings{Provider: c.provider, Domains: []string{"emaar.example"}}
		if got := s.Addresses(c.claims); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

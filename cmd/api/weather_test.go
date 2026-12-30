package main

import (
	"net/http"
	"testing"
)

// Without a contact the weather service is not asked, and the API says so.
func TestWeatherIsForPeopleWhoSignedIn(t *testing.T) {
	s := newServer(t, nil)
	account, _ := s.signedInAdmin("weather@e2e.example")
	s.do("GET", "/api/v1/weather", request{tenant: account.Slug}).want(http.StatusUnauthorized, "")
	s.do("GET", "/api/v1/weather", request{tenant: account.Slug, bearer: s.login(account.Slug, account.adminEmail, ownPassword).AccessToken}).
		want(http.StatusServiceUnavailable, "weather_unavailable")
}

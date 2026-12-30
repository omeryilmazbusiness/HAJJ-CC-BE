package http_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestProfilePhotoRoutes(t *testing.T) {
	a := newAPI(t, options{})
	admin, _ := a.signedIn(a.admin("acme", adminEmail))
	amir := a.member("amir@acme.example", "Amir")
	token, _ := a.signedIn(amir)
	do := func(method, path, body, token string) response {
		return a.do(request{method: method, path: "/api/v1/" + path, body: body, token: token})
	}

	if me := do("GET", "me", "", token); me.body["photo_url"] != nil {
		t.Errorf("a photo before there is one: %v", me.body)
	}
	set := do("PUT", "me/photo", "own picture", token)
	a.want(set, http.StatusOK, "")
	url := set.str("photo_url")
	if !strings.Contains(url, amir.id.String()) || set.header.Get("Cache-Control") != "no-store" {
		t.Errorf("the answer is %v with %v", set.body, set.header)
	}
	if got := do("GET", "me", "", token).str("photo_url"); got != url {
		t.Errorf("/me shows %q, want %q", got, url)
	}
	if got := do("GET", "users/"+amir.id.String(), "", admin).str("photo_url"); got != url {
		t.Errorf("the staff list shows %q, want %q", got, url)
	}

	path := "users/" + amir.id.String() + "/photo"
	a.want(do("PUT", path, "x", ""), http.StatusUnauthorized, "invalid_token")
	a.want(do("PUT", path, "x", token), http.StatusForbidden, "permission_denied")
	a.want(do("DELETE", path, "", token), http.StatusForbidden, "permission_denied")
	a.want(do("PUT", "me/photo", strings.Repeat("x", 8<<20+1), token), http.StatusRequestEntityTooLarge, "body_too_large")
	a.want(do("PUT", path, "by the admin", admin), http.StatusOK, "")
	a.want(do("PUT", "users/not-an-id/photo", "x", admin), http.StatusNotFound, "user_not_found")
	a.want(do("DELETE", path, "", admin), http.StatusNoContent, "")
	a.want(do("DELETE", "me/photo", "", token), http.StatusNoContent, "")
	if n := len(a.photos.Files()); n != 0 {
		t.Errorf("%d files are left", n)
	}
}

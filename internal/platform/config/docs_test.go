package config

import "testing"

func TestDocsEnabled(t *testing.T) {
	for _, c := range []struct {
		raw, env string
		want     bool
	}{
		{"", EnvDevelopment, true}, {"", "production", false}, {"true", "production", true},
		{"false", EnvDevelopment, false}, {" TRUE ", "staging", true},
	} {
		if got := docsEnabled(c.raw, c.env); got != c.want {
			t.Errorf("docsEnabled(%q,%q)=%v want %v", c.raw, c.env, got, c.want)
		}
	}
}

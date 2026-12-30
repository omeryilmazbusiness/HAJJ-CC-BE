package domain_test

import (
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/domain"
)

func TestSeriesAt(t *testing.T) {
	noon := time.Date(2027, 5, 15, 12, 0, 0, 0, time.UTC)
	s := domain.Series{{At: noon, Celsius: 40}, {At: noon.Add(time.Hour), Celsius: 42}, {At: noon.Add(9 * time.Hour), Celsius: 30}}
	for _, c := range []struct {
		name  string
		after time.Duration
		want  float64
		ok    bool
	}{
		{"on a point", 0, 40, true},
		{"between two points", 15 * time.Minute, 40.5, true},
		{"before the first", -time.Minute, 0, false},
		{"after the last", 10 * time.Hour, 0, false},
		{"in a hole", 2 * time.Hour, 0, false},
	} {
		if got, ok := s.At(noon.Add(c.after)); got != c.want || ok != c.ok {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if _, ok := (domain.Series)(nil).At(noon); ok {
		t.Error("an empty series knows a temperature")
	}
}

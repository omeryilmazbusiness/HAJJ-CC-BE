// Package domain holds how warm it is at the holy sites.
package domain

import (
	"sort"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var ErrUnavailable = apperr.Unavailable("weather_unavailable", "The temperature is not known right now.")

// Place is a point on the ground. The height matters: a weather model has
// coarse squares, and its value is corrected to it.
type Place struct {
	Code     string
	Lat, Lon float64
	AltM     int
}

// Places are the middles of the two camp areas; the heights are those at which
// the tents on the maps stand (median).
var Places = []Place{
	{Code: "ARAFAT", Lat: 21.3550, Lon: 39.9840, AltM: 321},
	{Code: "MINA", Lat: 21.4140, Lon: 39.8930, AltM: 369},
}

// Point is the air temperature at one moment.
type Point struct {
	At      time.Time
	Celsius float64
}

// Series is the course of the temperature at one place, oldest first.
type Series []Point

// maxGap is the longest step between two points that is still bridged.
const maxGap = 6 * time.Hour

// At returns the temperature at a moment inside the series, on the straight
// line between the points before and after it.
func (s Series) At(t time.Time) (float64, bool) {
	i := sort.Search(len(s), func(i int) bool { return !s[i].At.Before(t) })
	if i == len(s) {
		return 0, false
	}
	next := s[i]
	if next.At.Equal(t) {
		return next.Celsius, true
	}
	if i == 0 {
		return 0, false
	}
	before := s[i-1]
	gap := next.At.Sub(before.At)
	if gap > maxGap {
		return 0, false
	}
	return before.Celsius + (next.Celsius-before.Celsius)*float64(t.Sub(before.At))/float64(gap), true
}

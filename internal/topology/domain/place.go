package domain

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Limits of what a camp can look like. The tolerances are what neighbours in
// surveyed plans already differ by.
const (
	maxParcels      = 40
	maxCorners      = 500
	minParcelM2     = 100
	maxCampSpanM    = 5_000
	maxGateOffM     = 1.0
	maxOverlapM     = 1.0 // between two camps
	maxOutsideM     = 1.0 // a tent beyond the boundary of its camp
	maxTentOverlapM = 0.2 // between two tents
	// A tent that moved less than this stands where it was.
	placeRoundingM   = 0.05
	placeRoundingDeg = 0.02
)

// GeoPoint is a point on the ground, in degrees.
type GeoPoint struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func (p GeoPoint) valid() bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lng >= -180 && p.Lng <= 180 && p != GeoPoint{}
}

// CampPlace is where a camp lies: the outline of each parcel, with its corners
// in order and the first one not repeated, and the gate on one of them.
type CampPlace struct {
	Parcels [][]GeoPoint `json:"parcels"`
	Gate    GeoPoint     `json:"gate"`
	Source  string       `json:"source"` // survey, plan or map
}

// SetCenter says where the region lies. Nil takes it back.
func (r *Region) SetCenter(center *GeoPoint, now time.Time) error {
	if center != nil && !center.valid() {
		return ErrRegionInvalid.WithFields(map[string]string{"center": "must be a latitude and a longitude"})
	}
	r.Center, r.UpdatedAt = center, storable(now)
	return nil
}

// SetPlace says where the camp lies. The outline must be one that a camp can
// have; whether other camps are in the way is for ClearOf to say.
func (c *Camp) SetPlace(p CampPlace, now time.Time) error {
	if fields := p.problems(); len(fields) > 0 {
		return ErrCampPlaceInvalid.WithFields(fields)
	}
	c.Place, c.UpdatedAt = &p, storable(now)
	return nil
}

func (p CampPlace) problems() map[string]string {
	fields := map[string]string{}
	if p.Source != "survey" && p.Source != "plan" && p.Source != "map" {
		fields["source"] = "must be survey, plan or map"
	}
	if len(p.Parcels) < 1 || len(p.Parcels) > maxParcels {
		fields["parcels"] = fmt.Sprintf("must be between 1 and %d parcels", maxParcels)
		return fields
	}
	for i, corners := range p.Parcels {
		if len(corners) < 3 || len(corners) > maxCorners {
			fields[fmt.Sprintf("parcels[%d]", i)] = fmt.Sprintf("must have between 3 and %d corners", maxCorners)
		}
		for j, corner := range corners {
			if !corner.valid() {
				fields[fmt.Sprintf("parcels[%d][%d]", i, j)] = "must be a latitude and a longitude"
			}
		}
	}
	if !p.Gate.valid() {
		fields["gate"] = "must be a latitude and a longitude"
	}
	if len(fields) > 0 {
		return fields
	}
	on := groundAt(p.Parcels[0][0])
	outlines := on.outlines(p)
	for i, ring := range outlines {
		key := fmt.Sprintf("parcels[%d]", i)
		switch a, b := ring.crossing(); {
		case ring.span(outlines[0][0]) > maxCampSpanM:
			fields[key] = "lies too far away from the rest of the camp"
		case a >= 0:
			fields[key] = fmt.Sprintf("the sides after corners %d and %d cross", a+1, b+1)
		case ring.area() < minParcelM2:
			fields[key] = fmt.Sprintf("must be at least %d m²", minParcelM2)
		}
	}
	if len(fields) > 0 {
		return fields
	}
	for i, ring := range outlines {
		for j := range i {
			if ring.overlaps(outlines[j]) {
				fields[fmt.Sprintf("parcels[%d]", i)] = fmt.Sprintf("lies over parcels[%d]", j)
			}
		}
	}
	gate, off := on.xy(p.Gate), math.Inf(1)
	for _, ring := range outlines {
		off = min(off, ring.toEdge(gate))
	}
	if off > maxGateOffM {
		fields["gate"] = "must be on the boundary"
	}
	return fields
}

// ClearOf reports the first camp whose ground this one would lie over.
func (c *Camp) ClearOf(others []*Camp) error {
	if c.Place == nil {
		return nil
	}
	on := groundAt(c.Place.Parcels[0][0])
	own := on.outlines(*c.Place)
	for _, other := range others {
		if other.ID == c.ID || other.Place == nil {
			continue
		}
		for _, theirs := range on.outlines(*other.Place) {
			if slices.ContainsFunc(own, theirs.overlaps) {
				return ErrCampPlaceTaken.WithFields(map[string]string{"camp": other.Name})
			}
		}
	}
	return nil
}

// StandingTent is where one tent of a camp stands. At is the zero point for a
// tent whose place nobody has given in degrees.
type StandingTent struct {
	ID             uuid.UUID
	Number         int
	At             GeoPoint
	WidthM         float64
	LengthM        float64
	RotationY      float64 // degrees
	ScenePosition  [3]float64
	OnScene, Moved bool
}

// Standing is the place of the tent, and whether it has one.
func (t *Tent) Standing() (StandingTent, bool) {
	s := StandingTent{
		ID: t.ID, Number: t.Number, At: GeoPoint{Lat: t.Coordinates.Lat, Lng: t.Coordinates.Lng}, WidthM: t.Dimensions.WidthM, LengthM: t.Dimensions.LengthM,
		RotationY: t.Scene.RotationY, ScenePosition: t.Scene.Position, OnScene: t.Scene.HasPosition,
	}
	return s, s.placed()
}

func (s StandingTent) placed() bool { return s.At != GeoPoint{} && s.WidthM > 0 && s.LengthM > 0 }

// StaysAs reports whether the tent takes up the same ground as before. A tent
// that only gets its degrees, and stays where it was on the 3D map, does.
func (s StandingTent) StaysAs(before StandingTent) bool {
	if s.WidthM != before.WidthM || s.LengthM != before.LengthM {
		return false
	}
	turn := math.Abs(math.Mod(s.RotationY-before.RotationY, 360))
	if min(turn, 360-turn) > placeRoundingDeg {
		return false
	}
	if s.placed() && before.placed() {
		return groundAt(s.At).xy(before.At).dist(point{}) < placeRoundingM
	}
	a, b := s.ScenePosition, before.ScenePosition
	return s.OnScene == before.OnScene && math.Hypot(a[0]-b[0], a[2]-b[2]) < placeRoundingM
}

// CheckTents reports tents that stand outside the camp, and tents that were
// moved onto others. Those that stay where they were may keep touching: plans
// of finished camps hold such pairs.
func (c *Camp) CheckTents(tents []StandingTent) error {
	if c.Place == nil {
		return nil
	}
	on := groundAt(c.Place.Parcels[0][0])
	outlines := on.outlines(*c.Place)
	type drawn struct {
		StandingTent
		corners outline
		at      point
	}
	var all []drawn
	var out []int
	for _, t := range tents {
		if !t.placed() {
			continue
		}
		d := drawn{t, on.corners(t), on.xy(t.At)}
		beyond := math.Inf(1)
		for _, ring := range outlines {
			beyond = min(beyond, d.corners.beyond(ring))
		}
		if beyond > maxOutsideM {
			out = append(out, t.Number)
		}
		all = append(all, d)
	}
	if len(out) > 0 {
		return ErrTentOutsideCamp.WithFields(map[string]string{"tents": numbers(out)})
	}
	var hit []int
	for i, a := range all {
		for _, b := range all[:i] {
			if !a.Moved && !b.Moved {
				continue
			}
			if reach := (math.Hypot(a.WidthM, a.LengthM) + math.Hypot(b.WidthM, b.LengthM)) / 2; a.at.dist(b.at) > reach {
				continue
			}
			if a.corners.depth(b.corners) > maxTentOverlapM {
				hit = append(hit, a.Number, b.Number)
			}
		}
	}
	if len(hit) > 0 {
		return ErrTentsOverlap.WithFields(map[string]string{"tents": numbers(hit)})
	}
	return nil
}

func numbers(all []int) string {
	slices.Sort(all)
	all = slices.Compact(all)
	words := make([]string, len(all))
	for i, n := range all {
		words[i] = fmt.Sprint(n)
	}
	return strings.Join(words, ", ")
}

// --- plane geometry -----------------------------------------------------------

// point is metres east and metres south of a fixed point, as on the maps.
type point [2]float64

func (p point) dist(q point) float64 { return math.Hypot(p[0]-q[0], p[1]-q[1]) }

// ground turns degrees into metres around one point. Over the few kilometres
// of a sector the earth is flat enough for that.
type ground struct {
	from  GeoPoint
	north float64
	east  float64
}

// groundAt takes the length of a degree on the ellipsoid at that latitude.
func groundAt(p GeoPoint) ground {
	phi := p.Lat * math.Pi / 180
	return ground{
		from:  p,
		north: 111132.92 - 559.82*math.Cos(2*phi) + 1.175*math.Cos(4*phi),
		east:  111412.84*math.Cos(phi) - 93.5*math.Cos(3*phi) + 0.118*math.Cos(5*phi),
	}
}

func (g ground) xy(p GeoPoint) point {
	return point{(p.Lng - g.from.Lng) * g.east, (g.from.Lat - p.Lat) * g.north}
}

func (g ground) outlines(p CampPlace) []outline {
	all := make([]outline, len(p.Parcels))
	for i, corners := range p.Parcels {
		all[i] = make(outline, len(corners))
		for j, corner := range corners {
			all[i][j] = g.xy(corner)
		}
	}
	return all
}

func (g ground) corners(t StandingTent) outline {
	at := g.xy(t.At)
	sin, cos := math.Sincos(t.RotationY * math.Pi / 180)
	ring := make(outline, 0, 4)
	for _, k := range [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
		a, b := k[0]*t.WidthM/2, k[1]*t.LengthM/2
		ring = append(ring, point{at[0] + a*cos - b*sin, at[1] + a*sin + b*cos})
	}
	return ring
}

// outline is a closed shape: the last corner is joined to the first.
type outline []point

func (r outline) side(i int) (a, b point) { return r[i], r[(i+1)%len(r)] }

func (r outline) area() float64 {
	sum := 0.0
	for i := range r {
		a, b := r.side(i)
		sum += a[0]*b[1] - b[0]*a[1]
	}
	return math.Abs(sum) / 2
}

func (r outline) span(from point) float64 {
	far := 0.0
	for _, p := range r {
		far = max(far, p.dist(from))
	}
	return far
}

// crossing returns two sides that cut one another, or -1.
func (r outline) crossing() (int, int) {
	turn := func(p, q, s point) float64 { return (q[0]-p[0])*(s[1]-p[1]) - (q[1]-p[1])*(s[0]-p[0]) }
	for i := range r {
		a, b := r.side(i)
		for j := i + 2; j < len(r); j++ {
			if (j+1)%len(r) == i {
				continue
			}
			c, d := r.side(j)
			if turn(a, b, c)*turn(a, b, d) < 0 && turn(c, d, a)*turn(c, d, b) < 0 {
				return i, j
			}
		}
	}
	return -1, -1
}

func (r outline) holds(p point) bool {
	in := false
	for i := range r {
		a, b := r.side(i)
		if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

func (r outline) toEdge(p point) float64 {
	near := math.Inf(1)
	for i := range r {
		a, b := r.side(i)
		dx, dz := b[0]-a[0], b[1]-a[1]
		t := 0.0
		if long := dx*dx + dz*dz; long > 0 {
			t = max(0, min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dz)/long))
		}
		near = min(near, p.dist(point{a[0] + dx*t, a[1] + dz*t}))
	}
	return near
}

// overlaps reports whether the shapes lie over one another by more than
// neighbours in surveyed plans do.
func (r outline) overlaps(other outline) bool { return r.reaches(other) || other.reaches(r) }

// reaches walks along the outline, close enough to find every overlap that
// matters.
func (r outline) reaches(other outline) bool {
	for i := range r {
		a, b := r.side(i)
		n := max(1, math.Ceil(a.dist(b)/2))
		for k := range int(n) {
			t := float64(k) / n
			p := point{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
			if other.deepIn(p) {
				return true
			}
			// Where both outlines run on the same line, as with a parcel that is
			// entered twice, only the ground just inside of it tells.
			for _, in := range [2]float64{1.05 * maxOverlapM, -1.05 * maxOverlapM} {
				q := point{p[0] - (b[1]-a[1])/a.dist(b)*in, p[1] + (b[0]-a[0])/a.dist(b)*in}
				if r.deepIn(q) && other.deepIn(q) {
					return true
				}
			}
		}
	}
	return false
}

// deepIn reports whether the point lies further inside than neighbours differ.
func (r outline) deepIn(p point) bool { return r.holds(p) && r.toEdge(p) > maxOverlapM }

// beyond is how far a tent sticks out of a parcel.
func (r outline) beyond(parcel outline) float64 {
	most := 0.0
	for _, p := range r {
		if !parcel.holds(p) {
			most = max(most, parcel.toEdge(p))
		}
	}
	// A corner of the parcel may reach into the tent between the tent's corners.
	for _, p := range parcel {
		if r.holds(p) {
			most = max(most, r.toEdge(p))
		}
	}
	return most
}

// depth is how far two rectangles stand in one another, along the direction in
// which it is least.
func (r outline) depth(other outline) float64 {
	least := math.Inf(1)
	for _, ring := range []outline{r, other} {
		for i := range 2 {
			a, b := ring.side(i)
			long := a.dist(b)
			ux, uz := (b[0]-a[0])/long, (b[1]-a[1])/long
			span := func(q outline) (lo, hi float64) {
				lo, hi = math.Inf(1), math.Inf(-1)
				for _, p := range q {
					at := p[0]*ux + p[1]*uz
					lo, hi = min(lo, at), max(hi, at)
				}
				return lo, hi
			}
			a0, a1 := span(r)
			b0, b1 := span(other)
			least = min(least, min(a1, b1)-max(a0, b0))
		}
	}
	return max(0, least)
}

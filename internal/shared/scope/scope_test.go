package scope_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// A small organization: two sectors; the first has two regions, the first
// region two camps, the first camp two tents.
var (
	mina, arafat   = uuid.New(), uuid.New()
	turkey, egypt  = uuid.New(), uuid.New()
	campA, campB   = uuid.New(), uuid.New()
	tent1, tent2   = uuid.New(), uuid.New()
	otherRegion    = uuid.New()
	sectorMina     = scope.Path{SectorID: mina}
	sectorArafat   = scope.Path{SectorID: arafat}
	regionTurkey   = scope.Path{SectorID: mina, RegionID: turkey}
	regionEgypt    = scope.Path{SectorID: mina, RegionID: egypt}
	regionInArafat = scope.Path{SectorID: arafat, RegionID: otherRegion}
	pathCampA      = scope.Path{SectorID: mina, RegionID: turkey, CampID: campA}
	pathCampB      = scope.Path{SectorID: mina, RegionID: turkey, CampID: campB}
	pathTent1      = scope.Path{SectorID: mina, RegionID: turkey, CampID: campA, TentID: tent1}
	pathTent2      = scope.Path{SectorID: mina, RegionID: turkey, CampID: campA, TentID: tent2}
	company        = scope.Path{}
)

func TestPathKnowsItsLevel(t *testing.T) {
	cases := []struct {
		path scope.Path
		kind scope.Kind
		node uuid.UUID
	}{
		{company, scope.Company, uuid.Nil},
		{sectorMina, scope.Sector, mina},
		{regionTurkey, scope.Region, turkey},
		{pathCampA, scope.Camp, campA},
		{pathTent1, scope.Tent, tent1},
	}
	for _, c := range cases {
		if c.path.Kind() != c.kind || c.path.NodeID() != c.node || !c.path.Valid() {
			t.Errorf("%+v: kind %s node %s valid %t, want %s %s true", c.path, c.path.Kind(), c.path.NodeID(), c.path.Valid(), c.kind, c.node)
		}
	}
	if pathTent1.ID(scope.Region) != turkey || pathTent1.ID(scope.Company) != uuid.Nil || sectorMina.ID(scope.Camp) != uuid.Nil {
		t.Error("ID must return the path's id at a level, or nil")
	}
}

func TestPathWithGapsIsInvalid(t *testing.T) {
	for _, p := range []scope.Path{
		{RegionID: turkey},
		{SectorID: mina, CampID: campA},
		{SectorID: mina, RegionID: turkey, TentID: tent1},
		{TentID: tent1},
	} {
		if p.Valid() {
			t.Errorf("%+v must be invalid", p)
		}
	}
}

func TestContains(t *testing.T) {
	cases := []struct {
		name   string
		outer  scope.Path
		inner  scope.Path
		inside bool
	}{
		{"the company contains everything", company, pathTent1, true},
		{"the company contains itself", company, company, true},
		{"a node contains itself", pathCampA, pathCampA, true},
		{"a sector contains its tents", sectorMina, pathTent1, true},
		{"a region contains its camps", regionTurkey, pathCampB, true},
		{"a camp contains its tents", pathCampA, pathTent2, true},
		{"a node does not contain its parent", pathCampA, regionTurkey, false},
		{"a node does not contain the company", sectorMina, company, false},
		{"siblings do not contain each other", pathCampA, pathCampB, false},
		{"a tent does not contain its sibling", pathTent1, pathTent2, false},
		{"another sector is outside", sectorArafat, pathTent1, false},
		{"another region is outside", regionEgypt, pathCampA, false},
	}
	for _, c := range cases {
		if got := c.outer.Contains(c.inner); got != c.inside {
			t.Errorf("%s: got %t", c.name, got)
		}
	}
}

func TestEmptySetCoversNothing(t *testing.T) {
	var none scope.Set
	if !none.Empty() || none.Unrestricted() {
		t.Fatal("the zero set must be empty")
	}
	for _, p := range []scope.Path{company, sectorMina, pathTent1} {
		if none.Covers(p) || none.Touches(p) {
			t.Errorf("the empty set reaches %+v", p)
		}
	}
}

func TestAllCoversEverything(t *testing.T) {
	all := scope.All()
	if all.Empty() || !all.Unrestricted() {
		t.Fatal("All must be unrestricted")
	}
	for _, p := range []scope.Path{company, sectorMina, pathTent1} {
		if !all.Covers(p) || !all.Touches(p) {
			t.Errorf("All does not reach %+v", p)
		}
	}
}

func TestSetCoversItsSubtreesOnly(t *testing.T) {
	// A supervisor of the Turkey region who is also an amir of one tent...
	// in the same region, and manager of nothing in Arafat.
	set := scope.Of(regionTurkey, pathTent1)

	for _, p := range []scope.Path{regionTurkey, pathCampA, pathCampB, pathTent1, pathTent2} {
		if !set.Covers(p) {
			t.Errorf("%+v must be covered", p)
		}
	}
	for _, p := range []scope.Path{company, sectorMina, regionEgypt, sectorArafat, regionInArafat} {
		if set.Covers(p) {
			t.Errorf("%+v must not be covered", p)
		}
	}
}

func TestTouchesAddsAncestorsAsContext(t *testing.T) {
	set := scope.Of(pathTent1)

	for _, p := range []scope.Path{pathTent1, pathCampA, regionTurkey, sectorMina} {
		if !set.Touches(p) {
			t.Errorf("%+v is the tent or above it and must be touched", p)
		}
	}
	for _, p := range []scope.Path{pathTent2, pathCampB, regionEgypt, sectorArafat} {
		if set.Touches(p) {
			t.Errorf("%+v is beside the tent and must not be touched", p)
		}
	}
	if set.Covers(pathCampA) {
		t.Error("seeing the camp as context must not mean covering it")
	}
}

// The company is not a node. A grant that lost its path must not turn into
// a grant on everything.
func TestOfIgnoresTheCompanyAndBrokenPaths(t *testing.T) {
	set := scope.Of(company, scope.Path{RegionID: turkey}, scope.Path{TentID: tent1})
	if !set.Empty() {
		t.Fatalf("got a set that is not empty: %+v", set)
	}
	if set.Covers(pathTent1) || set.Covers(company) {
		t.Error("a malformed path widened the set")
	}
}

func TestUnion(t *testing.T) {
	both := scope.Of(pathCampA).Union(scope.Of(regionEgypt, pathCampA))
	if !both.Covers(pathTent1) || !both.Covers(regionEgypt) || both.Covers(pathCampB) {
		t.Error("the union must reach exactly what either set reaches")
	}
	if got := both.IDs(scope.Camp); len(got) != 1 {
		t.Errorf("the union lists camp A %d times", len(got))
	}
	if !scope.Of(pathCampA).Union(scope.All()).Unrestricted() || !scope.All().Union(scope.Set{}).Unrestricted() {
		t.Error("a union with everything is everything")
	}
	if !(scope.Set{}).Union(scope.Set{}).Empty() {
		t.Error("the union of nothing with nothing is nothing")
	}
}

// IDs and AncestorIDs are what queries are built from; they must say the
// same as Covers and Touches.
func TestIDsDescribeTheSet(t *testing.T) {
	set := scope.Of(sectorArafat, regionEgypt, pathCampB, pathTent1)

	want := map[scope.Kind][]uuid.UUID{
		scope.Sector: {arafat}, scope.Region: {egypt}, scope.Camp: {campB}, scope.Tent: {tent1},
	}
	for kind, ids := range want {
		if got := set.IDs(kind); !slices.Equal(got, ids) {
			t.Errorf("IDs(%s) = %v, want %v", kind, got, ids)
		}
	}
	if got := set.IDs(scope.Company); got != nil {
		t.Errorf("IDs(company) = %v", got)
	}

	// Mina is above the region, the camp and the tent, and listed once.
	if got := set.AncestorIDs(scope.Sector); !slices.Equal(got, []uuid.UUID{mina}) {
		t.Errorf("AncestorIDs(sector) = %v, want Mina only: Arafat is in the set itself", got)
	}
	if got := set.AncestorIDs(scope.Region); !slices.Equal(got, []uuid.UUID{turkey}) {
		t.Errorf("AncestorIDs(region) = %v, want Turkey only", got)
	}
	if got := set.AncestorIDs(scope.Camp); !slices.Equal(got, []uuid.UUID{campA}) {
		t.Errorf("AncestorIDs(camp) = %v, want camp A only", got)
	}
	if got := set.AncestorIDs(scope.Tent); got != nil {
		t.Errorf("AncestorIDs(tent) = %v; nothing is below a tent", got)
	}
}

func TestKinds(t *testing.T) {
	for _, k := range scope.Kinds() {
		inTree := k != scope.Company && k != scope.Contractor
		if k.InTree() != inTree {
			t.Errorf("%s.InTree() = %t", k, k.InTree())
		}
	}
}

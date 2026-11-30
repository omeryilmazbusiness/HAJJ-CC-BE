package pg_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	sector = scope.Path{SectorID: uuid.New()}
	region = scope.Path{SectorID: sector.SectorID, RegionID: uuid.New()}
	camp   = scope.Path{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: uuid.New()}
	tent   = scope.Path{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: camp.CampID, TentID: uuid.New()}

	// The columns of a table of records that hang on tents, and of the
	// tables of the nodes themselves.
	recordColumns = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "camp_id", Tent: "tent_id"}
	sectorColumns = pg.ScopeColumns{Sector: "id"}
	regionColumns = pg.ScopeColumns{Sector: "sector_id", Region: "id"}
	campColumns   = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "id"}
)

func ids(paths ...uuid.UUID) []uuid.UUID { return paths }

func wantArgs(t *testing.T, got []any, want ...[]uuid.UUID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if list, ok := got[i].([]uuid.UUID); !ok || !slices.Equal(list, want[i]) {
			t.Errorf("arg %d = %v, want %v", i+1, got[i], want[i])
		}
	}
}

func TestCovered(t *testing.T) {
	t.Run("the whole company needs no condition", func(t *testing.T) {
		var args []any
		if got := pg.Covered(scope.All(), recordColumns, &args); got != "TRUE" || len(args) != 0 {
			t.Errorf("got %q with %v", got, args)
		}
	})
	// The safe side of every mistake: no grant, no rows.
	t.Run("an empty set matches nothing", func(t *testing.T) {
		var args []any
		if got := pg.Covered(scope.Set{}, recordColumns, &args); got != "FALSE" || len(args) != 0 {
			t.Errorf("got %q with %v", got, args)
		}
	})
	t.Run("one node per level", func(t *testing.T) {
		var args []any
		got := pg.Covered(scope.Of(tent, camp, region, sector), recordColumns, &args)
		want := "(sector_id = ANY($1) OR region_id = ANY($2) OR camp_id = ANY($3) OR tent_id = ANY($4))"
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		wantArgs(t, args, ids(sector.SectorID), ids(region.RegionID), ids(camp.CampID), ids(tent.TentID))
	})
	t.Run("nodes of one level share a parameter", func(t *testing.T) {
		other := scope.Path{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: uuid.New()}
		var args []any
		got := pg.Covered(scope.Of(camp, other), recordColumns, &args)
		if got != "(camp_id = ANY($1))" {
			t.Errorf("got %s", got)
		}
		wantArgs(t, args, ids(camp.CampID, other.CampID))
	})
	t.Run("parameters continue after the caller's own", func(t *testing.T) {
		args := []any{"open", 50}
		got := pg.Covered(scope.Of(camp, tent), recordColumns, &args)
		if got != "(camp_id = ANY($3) OR tent_id = ANY($4))" {
			t.Errorf("got %s", got)
		}
		if len(args) != 4 || args[0] != "open" || args[1] != 50 {
			t.Errorf("the caller's arguments were disturbed: %v", args)
		}
	})
	// A table of camps has no tent column. A grant on a tent says nothing
	// about the camp as a whole, so it must not match the camp's row.
	t.Run("a level the table lacks matches nothing", func(t *testing.T) {
		var args []any
		if got := pg.Covered(scope.Of(tent), campColumns, &args); got != "FALSE" || len(args) != 0 {
			t.Errorf("got %q with %v", got, args)
		}
		got := pg.Covered(scope.Of(tent, sector), campColumns, &args)
		if got != "(sector_id = ANY($1))" {
			t.Errorf("got %s", got)
		}
		wantArgs(t, args, ids(sector.SectorID))
	})
	// Covered never widens to ancestors, whatever the table.
	t.Run("ancestors are not covered", func(t *testing.T) {
		var args []any
		if got := pg.Covered(scope.Of(camp), regionColumns, &args); got != "FALSE" {
			t.Errorf("a camp grant covers its region: %s", got)
		}
		if got := pg.Covered(scope.Of(region), sectorColumns, &args); got != "FALSE" {
			t.Errorf("a region grant covers its sector: %s", got)
		}
	})
}

func TestTouched(t *testing.T) {
	t.Run("the whole company and nothing", func(t *testing.T) {
		var args []any
		if got := pg.Touched(scope.All(), scope.Camp, campColumns, &args); got != "TRUE" {
			t.Errorf("got %q", got)
		}
		if got := pg.Touched(scope.Set{}, scope.Camp, campColumns, &args); got != "FALSE" || len(args) != 0 {
			t.Errorf("got %q with %v", got, args)
		}
	})
	// A camp manager sees the sector and the region the camp is in.
	t.Run("a grant below shows the node above", func(t *testing.T) {
		var args []any
		if got := pg.Touched(scope.Of(camp), scope.Sector, sectorColumns, &args); got != "(id = ANY($1))" {
			t.Errorf("sectors: %s", got)
		}
		wantArgs(t, args, ids(sector.SectorID))

		args = nil
		if got := pg.Touched(scope.Of(camp), scope.Region, regionColumns, &args); got != "(id = ANY($1))" {
			t.Errorf("regions: %s", got)
		}
		wantArgs(t, args, ids(region.RegionID))

		args = nil
		if got := pg.Touched(scope.Of(tent), scope.Camp, campColumns, &args); got != "(id = ANY($1))" {
			t.Errorf("camps: %s", got)
		}
		wantArgs(t, args, ids(camp.CampID))
	})
	// Only the nodes above: the camp's siblings in the region stay hidden.
	t.Run("the node itself is covered, not an ancestor", func(t *testing.T) {
		var args []any
		got := pg.Touched(scope.Of(camp), scope.Camp, campColumns, &args)
		if got != "(id = ANY($1))" {
			t.Errorf("got %s", got)
		}
		wantArgs(t, args, ids(camp.CampID))
	})
	t.Run("covered and context together", func(t *testing.T) {
		elsewhere := scope.Path{SectorID: uuid.New(), RegionID: uuid.New()}
		var args []any
		// Regions for someone who runs one region and one camp of another.
		got := pg.Touched(scope.Of(elsewhere, camp), scope.Region, regionColumns, &args)
		if got != "(id = ANY($1) OR id = ANY($2))" {
			t.Errorf("got %s", got)
		}
		wantArgs(t, args, ids(elsewhere.RegionID), ids(region.RegionID))
	})
	t.Run("an ancestor is listed once", func(t *testing.T) {
		sibling := scope.Path{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: uuid.New()}
		var args []any
		pg.Touched(scope.Of(camp, sibling, tent), scope.Region, regionColumns, &args)
		wantArgs(t, args, ids(region.RegionID))
	})
}

// The condition and scope.Set must agree on every combination: the SQL is
// the rule for lists, the Set is the rule for single records.
func TestConditionsAgreeWithTheSet(t *testing.T) {
	nodes := []scope.Path{sector, region, camp, tent,
		{SectorID: uuid.New()},
		{SectorID: sector.SectorID, RegionID: uuid.New()},
		{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: uuid.New()},
		{SectorID: sector.SectorID, RegionID: region.RegionID, CampID: camp.CampID, TentID: uuid.New()},
	}
	columnsOf := map[scope.Kind]pg.ScopeColumns{
		scope.Sector: sectorColumns, scope.Region: regionColumns, scope.Camp: campColumns,
		scope.Tent: {Sector: "sector_id", Region: "region_id", Camp: "camp_id", Tent: "id"},
	}
	// matches evaluates a condition the way PostgreSQL would for one row.
	matches := func(cols pg.ScopeColumns, row scope.Path, set scope.Set, ancestorsOf scope.Kind) bool {
		value := map[string]uuid.UUID{}
		for kind, column := range map[scope.Kind]string{scope.Sector: cols.Sector, scope.Region: cols.Region, scope.Camp: cols.Camp, scope.Tent: cols.Tent} {
			if column != "" {
				value[column] = row.ID(kind)
			}
		}
		var args []any
		if ancestorsOf == "" {
			pg.Covered(set, cols, &args)
		} else {
			pg.Touched(set, ancestorsOf, cols, &args)
		}
		// Every term is "<column> = ANY(<list>)"; rebuild which column each
		// list belongs to from the same walk the condition does.
		var lists [][]uuid.UUID
		for _, arg := range args {
			lists = append(lists, arg.([]uuid.UUID))
		}
		i := 0
		for _, kind := range []scope.Kind{scope.Sector, scope.Region, scope.Camp, scope.Tent} {
			column := map[scope.Kind]string{scope.Sector: cols.Sector, scope.Region: cols.Region, scope.Camp: cols.Camp, scope.Tent: cols.Tent}[kind]
			if column == "" {
				continue
			}
			if len(set.IDs(kind)) > 0 {
				if slices.Contains(lists[i], value[column]) {
					return true
				}
				i++
			}
			if kind == ancestorsOf && len(set.AncestorIDs(kind)) > 0 {
				if slices.Contains(lists[i], value[column]) {
					return true
				}
				i++
			}
		}
		return false
	}

	for _, grant := range nodes {
		set := scope.Of(grant)
		for _, row := range nodes {
			kind := row.Kind()
			name := fmt.Sprintf("a grant on a %s, a %s row", grant.Kind(), kind)
			if got, want := matches(columnsOf[kind], row, set, ""), set.Covers(row); got != want {
				t.Errorf("%s: Covered = %t, Set.Covers = %t", name, got, want)
			}
			if got, want := matches(columnsOf[kind], row, set, kind), set.Touches(row); got != want {
				t.Errorf("%s: Touched = %t, Set.Touches = %t", name, got, want)
			}
		}
	}
}

func TestIsForeignKeyViolation(t *testing.T) {
	if !pg.IsForeignKeyViolation(&pgconn.PgError{Code: "23503"}) {
		t.Error("a foreign key violation was not recognised")
	}
	if !pg.IsForeignKeyViolation(fmt.Errorf("delete: %w", &pgconn.PgError{Code: "23503"})) {
		t.Error("a wrapped foreign key violation was not recognised")
	}
	for _, err := range []error{nil, errors.New("boom"), &pgconn.PgError{Code: "23505"}} {
		if pg.IsForeignKeyViolation(err) {
			t.Errorf("%v reported as a foreign key violation", err)
		}
	}
}

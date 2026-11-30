package pg

import (
	"strconv"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ScopeColumns names the columns that hold a row's path in the organization
// tree. A level the table does not have is left empty. For a table of nodes
// the node's own level is its id column:
//
//	sectors: {Sector: "id"}
//	camps:   {Sector: "sector_id", Region: "region_id", Camp: "id"}
type ScopeColumns struct {
	Sector, Region, Camp, Tent string
}

func (c ScopeColumns) of(kind scope.Kind) string {
	switch kind {
	case scope.Sector:
		return c.Sector
	case scope.Region:
		return c.Region
	case scope.Camp:
		return c.Camp
	case scope.Tent:
		return c.Tent
	}
	return ""
}

var treeKinds = []scope.Kind{scope.Sector, scope.Region, scope.Camp, scope.Tent}

// Covered returns an SQL condition that holds for exactly the rows whose path
// set.Covers, and appends the arguments it refers to. It is how a list is
// narrowed to what the caller may act on:
//
//	args := []any{campID}
//	where := "camp_id = $1 AND " + pg.Covered(set, cols, &args)
//
// An empty set yields a condition that is never true.
func Covered(set scope.Set, cols ScopeColumns, args *[]any) string {
	return scopeCondition(set, cols, "", args)
}

// Touched is Covered for a table of nodes of one kind, widened the way
// set.Touches is: it also holds for the nodes above what the set covers,
// which the caller may see as context.
func Touched(set scope.Set, kind scope.Kind, cols ScopeColumns, args *[]any) string {
	return scopeCondition(set, cols, kind, args)
}

func scopeCondition(set scope.Set, cols ScopeColumns, ancestorsOf scope.Kind, args *[]any) string {
	if set.Unrestricted() {
		return "TRUE"
	}
	var terms []string
	add := func(column string, ids any) {
		*args = append(*args, ids)
		terms = append(terms, column+" = ANY($"+strconv.Itoa(len(*args))+")")
	}
	for _, kind := range treeKinds {
		column := cols.of(kind)
		if column == "" {
			continue
		}
		if ids := set.IDs(kind); len(ids) > 0 {
			add(column, ids)
		}
		if kind == ancestorsOf {
			if ids := set.AncestorIDs(kind); len(ids) > 0 {
				add(column, ids)
			}
		}
	}
	if len(terms) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(terms, " OR ") + ")"
}

const foreignKeyViolation = "23503"

// IsForeignKeyViolation reports whether err is a foreign-key violation: a
// row was deleted while others still refer to it, or refers to a row that
// does not exist.
func IsForeignKeyViolation(err error) bool {
	return hasCode(err, foreignKeyViolation)
}

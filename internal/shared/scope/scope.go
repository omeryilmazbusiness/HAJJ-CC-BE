// Package scope is the one place that knows what "within someone's part of
// the organization" means.
//
// A company's operation is a tree: sectors hold regions, regions hold camps,
// camps hold tents. People are responsible for nodes of that tree, and with a
// node for everything below it, never for what is above or beside it. Every
// module that stores something belonging to a place stores the place's Path,
// and every module that has to decide "may this user touch this record?" or
// "which records may this user list?" asks a Set. Nothing else in the code
// compares sector, region, camp or tent ids for authorization.
package scope

import (
	"slices"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// ErrOutOfScope refuses an action on something the caller can see but is not
// responsible for. What the caller cannot even see is "not found" instead.
var ErrOutOfScope = apperr.Forbidden("out_of_scope", "This is outside the part of the organization you manage.")

// Kind is the kind of node a role is held on.
type Kind string

const (
	// Company is the whole tenant: the root above every sector.
	Company Kind = "company"
	Sector  Kind = "sector"
	Region  Kind = "region"
	Camp    Kind = "camp"
	Tent    Kind = "tent"
	// Contractor is not a place in the tree: a role held on a contractor
	// reaches that contractor's own work and nothing of the tree.
	Contractor Kind = "contractor"
)

// Kinds lists every kind, from the root down, the non-tree kind last.
func Kinds() []Kind { return []Kind{Company, Sector, Region, Camp, Tent, Contractor} }

// InTree reports whether nodes of this kind are places below the company.
func (k Kind) InTree() bool { return k == Sector || k == Region || k == Camp || k == Tent }

// Path is the position of a node, or of a record that belongs to a node, in
// the tree: the ids from the sector down to where it sits. Levels below that
// are uuid.Nil. The zero Path is the company itself.
//
// A path is stored whole, not just its last id, so that "is this inside that
// sector?" never needs a lookup, in Go or in SQL.
type Path struct {
	SectorID uuid.UUID
	RegionID uuid.UUID
	CampID   uuid.UUID
	TentID   uuid.UUID
}

// Kind returns the level the path ends at.
func (p Path) Kind() Kind {
	switch {
	case p.TentID != uuid.Nil:
		return Tent
	case p.CampID != uuid.Nil:
		return Camp
	case p.RegionID != uuid.Nil:
		return Region
	case p.SectorID != uuid.Nil:
		return Sector
	}
	return Company
}

// ID returns the path's id at the given level, or uuid.Nil.
func (p Path) ID(kind Kind) uuid.UUID {
	switch kind {
	case Sector:
		return p.SectorID
	case Region:
		return p.RegionID
	case Camp:
		return p.CampID
	case Tent:
		return p.TentID
	}
	return uuid.Nil
}

// NodeID returns the id of the node the path ends at; uuid.Nil for the
// company.
func (p Path) NodeID() uuid.UUID { return p.ID(p.Kind()) }

// Valid reports whether the path has no gaps: a tent needs its camp, a camp
// its region, a region its sector.
func (p Path) Valid() bool {
	return (p.RegionID == uuid.Nil || p.SectorID != uuid.Nil) &&
		(p.CampID == uuid.Nil || p.RegionID != uuid.Nil) &&
		(p.TentID == uuid.Nil || p.CampID != uuid.Nil)
}

// Contains reports whether q is p itself or lies below it.
func (p Path) Contains(q Path) bool {
	return (p.SectorID == uuid.Nil || p.SectorID == q.SectorID) &&
		(p.RegionID == uuid.Nil || p.RegionID == q.RegionID) &&
		(p.CampID == uuid.Nil || p.CampID == q.CampID) &&
		(p.TentID == uuid.Nil || p.TentID == q.TentID)
}

// Set is a part of the tree: what a principal may read, or where it holds a
// particular permission. The zero Set is empty.
type Set struct {
	all   bool
	nodes []Path
}

// All is the whole company.
func All() Set { return Set{all: true} }

// Of is the union of the subtrees below the given nodes. The company is not
// a node: paths that are zero or have gaps are ignored, so a malformed grant
// can only ever reach less, never everything.
func Of(nodes ...Path) Set {
	var set Set
	for _, node := range nodes {
		if node.Kind() == Company || !node.Valid() || slices.Contains(set.nodes, node) {
			continue
		}
		set.nodes = append(set.nodes, node)
	}
	return set
}

// Union returns everything either set reaches.
func (s Set) Union(other Set) Set {
	if s.all || other.all {
		return All()
	}
	return Of(append(slices.Clone(s.nodes), other.nodes...)...)
}

// Unrestricted reports whether the set is the whole company.
func (s Set) Unrestricted() bool { return s.all }

// Empty reports whether the set reaches nothing at all.
func (s Set) Empty() bool { return !s.all && len(s.nodes) == 0 }

// Covers reports whether the record at p lies inside the set. This is the
// authorization question: only a covered record may be acted on.
func (s Set) Covers(p Path) bool {
	if s.all {
		return true
	}
	for _, node := range s.nodes {
		if node.Contains(p) {
			return true
		}
	}
	return false
}

// Touches reports whether the node at p is covered or is an ancestor of
// something covered. Ancestors are context, not authority: a camp manager
// may know which region and sector the camp is in, and nothing more about
// them.
func (s Set) Touches(p Path) bool {
	if s.Covers(p) {
		return true
	}
	for _, node := range s.nodes {
		if p.Contains(node) {
			return true
		}
	}
	return false
}

// IDs returns the ids of the set's own nodes of one kind. Together, the four
// lists are what a query needs to keep to covered rows: a row is covered if
// its sector is among the sectors, or its region among the regions, and so
// on down.
func (s Set) IDs(kind Kind) []uuid.UUID {
	var ids []uuid.UUID
	for _, node := range s.nodes {
		if node.Kind() == kind {
			ids = append(ids, node.NodeID())
		}
	}
	return ids
}

// AncestorIDs returns the ids, at one level, of the nodes above the set's
// own nodes: what Touches adds to Covers.
func (s Set) AncestorIDs(kind Kind) []uuid.UUID {
	var ids []uuid.UUID
	for _, node := range s.nodes {
		if id := node.ID(kind); id != uuid.Nil && node.Kind() != kind && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

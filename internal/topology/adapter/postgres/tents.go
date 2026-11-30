package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

const (
	tentColumns = "id, tenant_id, sector_id, region_id, camp_id, name, type, package_tier, package_grade, " +
		"public_kind, capacity, opens_minute, closes_minute, created_at, updated_at"
	tentNameConstraint = "tents_name_key"
)

// TentRepository implements the topology ports on the tents table.
type TentRepository struct {
	db *pg.DB
}

func NewTentRepository(db *pg.DB) *TentRepository { return &TentRepository{db: db} }

// tentRow is a tent the way the table holds it: what a type does not have
// is NULL.
type tentRow struct {
	tier, grade, kind *string
	capacity          *int32
	opens, closes     *int16
}

func rowOf(t *domain.Tent) tentRow {
	var row tentRow
	if t.Capacity > 0 {
		capacity := int32(t.Capacity)
		row.capacity = &capacity
	}
	switch t.Type {
	case domain.TentHajj:
		tier, grade := string(t.Package.Tier), string(t.Package.Grade)
		row.tier, row.grade = &tier, &grade
	case domain.TentPublic:
		kind, opens, closes := string(t.PublicKind), int16(t.Hours.OpensAt), int16(t.Hours.ClosesAt)
		row.kind, row.opens, row.closes = &kind, &opens, &closes
	}
	return row
}

func (r *TentRepository) Insert(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	row := rowOf(t)
	_, err = q.Exec(ctx,
		"INSERT INTO tents ("+tentColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)",
		t.ID, t.TenantID, t.SectorID, t.RegionID, t.CampID, t.Name, string(t.Type), row.tier, row.grade,
		row.kind, row.capacity, row.opens, row.closes, t.CreatedAt, t.UpdatedAt)
	return insertError(err)
}

// InsertAll stores the tents with a single statement, so an import of
// thousands costs one round trip and is atomic even on its own.
func (r *TentRepository) InsertAll(ctx context.Context, tents []*domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	n := len(tents)
	var (
		ids, tenants, sectors, regions, camps = make([]uuid.UUID, n), make([]uuid.UUID, n), make([]uuid.UUID, n), make([]uuid.UUID, n), make([]uuid.UUID, n)
		names, types                          = make([]string, n), make([]string, n)
		tiers, grades, kinds                  = make([]*string, n), make([]*string, n), make([]*string, n)
		capacities                            = make([]*int32, n)
		opens, closes                         = make([]*int16, n), make([]*int16, n)
		created, updated                      = make([]time.Time, n), make([]time.Time, n)
	)
	for i, t := range tents {
		row := rowOf(t)
		ids[i], tenants[i], sectors[i], regions[i], camps[i] = t.ID, t.TenantID, t.SectorID, t.RegionID, t.CampID
		names[i], types[i] = t.Name, string(t.Type)
		tiers[i], grades[i], kinds[i], capacities[i], opens[i], closes[i] = row.tier, row.grade, row.kind, row.capacity, row.opens, row.closes
		created[i], updated[i] = t.CreatedAt, t.UpdatedAt
	}
	_, err = q.Exec(ctx, `
		INSERT INTO tents (`+tentColumns+`)
		SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::uuid[], $4::uuid[], $5::uuid[], $6::text[], $7::text[],
		                     $8::text[], $9::text[], $10::text[], $11::integer[], $12::smallint[], $13::smallint[],
		                     $14::timestamptz[], $15::timestamptz[])`,
		ids, tenants, sectors, regions, camps, names, types, tiers, grades, kinds, capacities, opens, closes, created, updated)
	return insertError(err)
}

func insertError(err error) error {
	switch {
	case pg.IsUniqueViolation(err, tentNameConstraint):
		return domain.ErrTentNameTaken
	case pg.IsForeignKeyViolation(err):
		// The camp was deleted between the check and the insert.
		return domain.ErrCampNotFound
	case err != nil:
		return fmt.Errorf("insert tent: %w", err)
	}
	return nil
}

func (r *TentRepository) NamesTaken(ctx context.Context, campID uuid.UUID, names []string) ([]string, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT name FROM tents
		WHERE camp_id = $1 AND lower(name) IN (SELECT lower(n) FROM unnest($2::text[]) AS n)`, campID, names)
	if err != nil {
		return nil, fmt.Errorf("find taken tent names: %w", err)
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("find taken tent names: %w", err)
	}
	return taken, nil
}

func (r *TentRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	return r.findOne(ctx, "SELECT "+tentColumns+" FROM tents WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *TentRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	return r.findOne(ctx, "SELECT "+tentColumns+" FROM tents WHERE id = $1 FOR UPDATE", id)
}

// Update persists the editable attributes. A tent's place and type never
// change.
func (r *TentRepository) Update(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	row := rowOf(t)
	tag, err := q.Exec(ctx, `
		UPDATE tents SET name = $2, package_tier = $3, package_grade = $4, public_kind = $5, capacity = $6,
		       opens_minute = $7, closes_minute = $8, updated_at = $9
		WHERE id = $1`,
		t.ID, t.Name, row.tier, row.grade, row.kind, row.capacity, row.opens, row.closes, t.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, tentNameConstraint):
		return domain.ErrTentNameTaken
	case err != nil:
		return fmt.Errorf("update tent: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrTentNotFound
	}
	return nil
}

func (r *TentRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "tents", id, domain.ErrTentNotFound, domain.ErrTentInUse)
}

func (r *TentRepository) List(ctx context.Context, in app.TentFilter) ([]*domain.Tent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.equal("sector_id", in.SectorID)
	f.equal("region_id", in.RegionID)
	f.equal("camp_id", in.CampID)
	f.text("type", string(in.Type))
	// Nothing is below a tent, so there are no tents seen only as context.
	f.conditions = append(f.conditions, pg.Covered(in.Visible, tentPath, &f.args))
	query, args := f.query("SELECT "+tentColumns+" FROM tents", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tents: %w", err)
	}
	tents, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Tent, error) { return scanTent(row) })
	if err != nil {
		return nil, fmt.Errorf("list tents: %w", err)
	}
	return tents, nil
}

func (r *TentRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Tent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	tent, err := scanTent(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrTentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find tent: %w", err)
	}
	return tent, nil
}

func scanTent(row pgx.Row) (*domain.Tent, error) {
	var (
		t       domain.Tent
		tentTyp string
		stored  tentRow
	)
	err := row.Scan(&t.ID, &t.TenantID, &t.SectorID, &t.RegionID, &t.CampID, &t.Name, &tentTyp,
		&stored.tier, &stored.grade, &stored.kind, &stored.capacity, &stored.opens, &stored.closes,
		&t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.Type = domain.TentType(tentTyp)
	if stored.tier != nil && stored.grade != nil {
		t.Package = domain.PackageClass{Tier: domain.PackageTier(*stored.tier), Grade: domain.PackageGrade(*stored.grade)}
	}
	if stored.kind != nil {
		t.PublicKind = domain.PublicKind(*stored.kind)
	}
	if stored.capacity != nil {
		t.Capacity = int(*stored.capacity)
	}
	if stored.opens != nil && stored.closes != nil {
		t.Hours = domain.ServiceHours{OpensAt: domain.Minute(*stored.opens), ClosesAt: domain.Minute(*stored.closes)}
	}
	t.CreatedAt, t.UpdatedAt = t.CreatedAt.UTC(), t.UpdatedAt.UTC()
	return &t, nil
}

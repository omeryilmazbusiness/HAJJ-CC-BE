package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Where each table keeps a row's path. They are what turns a caller's scope
// into the condition of a list query.
var (
	sectorPath = pg.ScopeColumns{Sector: "id"}
	regionPath = pg.ScopeColumns{Sector: "sector_id", Region: "id"}
	campPath   = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "id"}
	tentPath   = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "camp_id", Tent: "id"}
)

// --- sectors ----------------------------------------------------------------

const (
	sectorColumns        = "id, tenant_id, code, name, created_at, updated_at"
	sectorNameConstraint = "sectors_name_key"
	sectorCodeConstraint = "sectors_code_key"
)

// SectorRepository implements the topology ports on the sectors table.
type SectorRepository struct {
	db *pg.DB
}

func NewSectorRepository(db *pg.DB) *SectorRepository { return &SectorRepository{db: db} }

func (r *SectorRepository) Insert(ctx context.Context, s *domain.Sector) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO sectors ("+sectorColumns+") VALUES ($1, $2, $3, $4, $5, $6)",
		s.ID, s.TenantID, s.Code, s.Name, s.CreatedAt, s.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, sectorNameConstraint):
		return domain.ErrSectorNameTaken
	case pg.IsUniqueViolation(err, sectorCodeConstraint):
		return domain.ErrSectorCodeTaken
	case err != nil:
		return fmt.Errorf("insert sector: %w", err)
	}
	return nil
}

func (r *SectorRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error) {
	return r.findOne(ctx, "SELECT "+sectorColumns+" FROM sectors WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *SectorRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error) {
	return r.findOne(ctx, "SELECT "+sectorColumns+" FROM sectors WHERE id = $1 FOR UPDATE", id)
}

func (r *SectorRepository) Update(ctx context.Context, s *domain.Sector) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "UPDATE sectors SET code = $2, name = $3, updated_at = $4 WHERE id = $1",
		s.ID, s.Code, s.Name, s.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, sectorNameConstraint):
		return domain.ErrSectorNameTaken
	case pg.IsUniqueViolation(err, sectorCodeConstraint):
		return domain.ErrSectorCodeTaken
	case err != nil:
		return fmt.Errorf("update sector: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrSectorNotFound
	}
	return nil
}

func (r *SectorRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "sectors", id, domain.ErrSectorNotFound, domain.ErrSectorInUse)
}

func (r *SectorRepository) List(ctx context.Context, in app.SectorFilter) ([]*domain.Sector, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.conditions = append(f.conditions, pg.Touched(in.Visible, scope.Sector, sectorPath, &f.args))
	query, args := f.query("SELECT "+sectorColumns+" FROM sectors", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list sectors: %w", err)
	}
	sectors, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Sector, error) { return scanSector(row) })
	if err != nil {
		return nil, fmt.Errorf("list sectors: %w", err)
	}
	return sectors, nil
}

func (r *SectorRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Sector, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	sector, err := scanSector(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrSectorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find sector: %w", err)
	}
	return sector, nil
}

func scanSector(row pgx.Row) (*domain.Sector, error) {
	var s domain.Sector
	if err := row.Scan(&s.ID, &s.TenantID, &s.Code, &s.Name, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.CreatedAt, s.UpdatedAt = s.CreatedAt.UTC(), s.UpdatedAt.UTC()
	return &s, nil
}

// --- regions ----------------------------------------------------------------

const (
	regionColumns        = "id, tenant_id, sector_id, code, name, country_code, center_lat, center_lng, created_at, updated_at"
	regionNameConstraint = "regions_name_key"
	regionCodeConstraint = "regions_code_key"
)

// RegionRepository implements the topology ports on the regions table.
type RegionRepository struct {
	db *pg.DB
}

func NewRegionRepository(db *pg.DB) *RegionRepository { return &RegionRepository{db: db} }

func (r *RegionRepository) Insert(ctx context.Context, region *domain.Region) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	lat, lng := degrees(region.Center)
	_, err = q.Exec(ctx, "INSERT INTO regions ("+regionColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)",
		region.ID, region.TenantID, region.SectorID, region.Code, region.Name, region.CountryCode, lat, lng, region.CreatedAt, region.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, regionNameConstraint):
		return domain.ErrRegionNameTaken
	case pg.IsUniqueViolation(err, regionCodeConstraint):
		return domain.ErrRegionCodeTaken
	case pg.IsForeignKeyViolation(err):
		// The sector was deleted between the check and the insert.
		return domain.ErrSectorNotFound
	case err != nil:
		return fmt.Errorf("insert region: %w", err)
	}
	return nil
}

func (r *RegionRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error) {
	return r.findOne(ctx, "SELECT "+regionColumns+" FROM regions WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *RegionRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Region, error) {
	return r.findOne(ctx, "SELECT "+regionColumns+" FROM regions WHERE id = $1 FOR UPDATE", id)
}

func (r *RegionRepository) Update(ctx context.Context, region *domain.Region) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	lat, lng := degrees(region.Center)
	tag, err := q.Exec(ctx, "UPDATE regions SET code = $2, name = $3, country_code = $4, center_lat = $5, center_lng = $6, updated_at = $7 WHERE id = $1",
		region.ID, region.Code, region.Name, region.CountryCode, lat, lng, region.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, regionNameConstraint):
		return domain.ErrRegionNameTaken
	case pg.IsUniqueViolation(err, regionCodeConstraint):
		return domain.ErrRegionCodeTaken
	case err != nil:
		return fmt.Errorf("update region: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrRegionNotFound
	}
	return nil
}

func (r *RegionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "regions", id, domain.ErrRegionNotFound, domain.ErrRegionInUse)
}

func (r *RegionRepository) List(ctx context.Context, in app.RegionFilter) ([]*domain.Region, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.equal("sector_id", in.SectorID)
	f.conditions = append(f.conditions, pg.Touched(in.Visible, scope.Region, regionPath, &f.args))
	query, args := f.query("SELECT "+regionColumns+" FROM regions", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list regions: %w", err)
	}
	regions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Region, error) { return scanRegion(row) })
	if err != nil {
		return nil, fmt.Errorf("list regions: %w", err)
	}
	return regions, nil
}

func (r *RegionRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Region, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	region, err := scanRegion(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrRegionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find region: %w", err)
	}
	return region, nil
}

// degrees are the two columns of a point that may be missing.
func degrees(p *domain.GeoPoint) (lat, lng *float64) {
	if p == nil {
		return nil, nil
	}
	return &p.Lat, &p.Lng
}

func scanRegion(row pgx.Row) (*domain.Region, error) {
	var r domain.Region
	var lat, lng *float64
	if err := row.Scan(&r.ID, &r.TenantID, &r.SectorID, &r.Code, &r.Name, &r.CountryCode, &lat, &lng, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	if lat != nil && lng != nil {
		r.Center = &domain.GeoPoint{Lat: *lat, Lng: *lng}
	}
	r.CreatedAt, r.UpdatedAt = r.CreatedAt.UTC(), r.UpdatedAt.UTC()
	return &r, nil
}

// --- camps ------------------------------------------------------------------

const (
	campColumns = "id, tenant_id, season_id, sector_id, region_id, number, name, " +
		"planned_pilgrims, official_places, package_class, ground_m2, square, transport, built_by, handover_paper, place, created_at, updated_at"
	campNameConstraint   = "camps_name_key"
	campNumberConstraint = "camps_number_key"
)

// CampRepository implements the topology ports on the camps table.
type CampRepository struct {
	db *pg.DB
}

func NewCampRepository(db *pg.DB) *CampRepository { return &CampRepository{db: db} }

func (r *CampRepository) Insert(ctx context.Context, c *domain.Camp) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO camps ("+campColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)",
		c.ID, c.TenantID, c.SeasonID, c.SectorID, c.RegionID, c.Number, c.Name,
		c.Plan.Pilgrims, c.Plan.OfficialPlaces, c.Plan.PackageClass, c.Plan.GroundM2, c.Plan.Square, c.Plan.Transport, c.Plan.BuiltBy, c.Plan.HandoverPaper,
		c.Place, c.CreatedAt, c.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, campNameConstraint):
		return domain.ErrCampNameTaken
	case pg.IsUniqueViolation(err, campNumberConstraint):
		return domain.ErrCampNumberTaken
	case pg.IsForeignKeyViolation(err):
		// The region was deleted between the check and the insert; the
		// season cannot have been, it is locked.
		return domain.ErrRegionNotFound
	case err != nil:
		return fmt.Errorf("insert camp: %w", err)
	}
	return nil
}

func (r *CampRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error) {
	return r.findOne(ctx, "SELECT "+campColumns+" FROM camps WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *CampRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error) {
	return r.findOne(ctx, "SELECT "+campColumns+" FROM camps WHERE id = $1 FOR UPDATE", id)
}

func (r *CampRepository) Update(ctx context.Context, c *domain.Camp) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `UPDATE camps SET name = $2, planned_pilgrims = $3, official_places = $4, package_class = $5, ground_m2 = $6,
			square = $7, transport = $8, built_by = $9, handover_paper = $10, place = $11, updated_at = $12 WHERE id = $1`,
		c.ID, c.Name, c.Plan.Pilgrims, c.Plan.OfficialPlaces, c.Plan.PackageClass, c.Plan.GroundM2,
		c.Plan.Square, c.Plan.Transport, c.Plan.BuiltBy, c.Plan.HandoverPaper, c.Place, c.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, campNameConstraint):
		return domain.ErrCampNameTaken
	case err != nil:
		return fmt.Errorf("update camp: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrCampNotFound
	}
	return nil
}

func (r *CampRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "camps", id, domain.ErrCampNotFound, domain.ErrCampInUse)
}

func (r *CampRepository) List(ctx context.Context, in app.CampFilter) ([]*domain.Camp, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.equal("season_id", in.SeasonID)
	f.equal("sector_id", in.SectorID)
	f.equal("region_id", in.RegionID)
	f.conditions = append(f.conditions, pg.Touched(in.Visible, scope.Camp, campPath, &f.args))
	query, args := f.query("SELECT "+campColumns+" FROM camps", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list camps: %w", err)
	}
	camps, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Camp, error) { return scanCamp(row) })
	if err != nil {
		return nil, fmt.Errorf("list camps: %w", err)
	}
	return camps, nil
}

func (r *CampRepository) LockPlaces(ctx context.Context, seasonID, sectorID uuid.UUID) ([]*domain.Camp, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	// A lock on the rows would not hold back a camp that is only being added.
	if _, err := q.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('camp places ' || $1::text || $2::text, 0))", seasonID, sectorID); err != nil {
		return nil, fmt.Errorf("lock the places of camps: %w", err)
	}
	rows, err := q.Query(ctx, "SELECT "+campColumns+" FROM camps WHERE season_id = $1 AND sector_id = $2 AND place IS NOT NULL ORDER BY id", seasonID, sectorID)
	if err != nil {
		return nil, fmt.Errorf("list the places of camps: %w", err)
	}
	camps, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Camp, error) { return scanCamp(row) })
	if err != nil {
		return nil, fmt.Errorf("list the places of camps: %w", err)
	}
	return camps, nil
}

func (r *CampRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Camp, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	camp, err := scanCamp(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrCampNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find camp: %w", err)
	}
	return camp, nil
}

func scanCamp(row pgx.Row) (*domain.Camp, error) {
	var c domain.Camp
	if err := row.Scan(&c.ID, &c.TenantID, &c.SeasonID, &c.SectorID, &c.RegionID, &c.Number, &c.Name,
		&c.Plan.Pilgrims, &c.Plan.OfficialPlaces, &c.Plan.PackageClass, &c.Plan.GroundM2, &c.Plan.Square, &c.Plan.Transport, &c.Plan.BuiltBy, &c.Plan.HandoverPaper,
		&c.Place, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return &c, nil
}

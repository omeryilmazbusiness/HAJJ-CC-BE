package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

const assetColumns = `id, tenant_id, sector_id, region_id, camp_id, tent_id, kind, local_code, name, place_code, status, notes, created_at, updated_at`

// AssetRepository stores site assets.
type AssetRepository struct{ db *pg.DB }

func NewAssetRepository(db *pg.DB) *AssetRepository { return &AssetRepository{db: db} }

func (r *AssetRepository) Insert(ctx context.Context, a *domain.SiteAsset) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO site_assets (`+assetColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		a.ID, a.TenantID, a.SectorID, a.RegionID, a.CampID, a.TentID,
		a.Kind, a.LocalCode, a.Name, a.PlaceCode, a.Status, a.Notes, a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.ErrAssetExists
		}
		return fmt.Errorf("insert site asset: %w", err)
	}
	return nil
}

func (r *AssetRepository) Update(ctx context.Context, a *domain.SiteAsset) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE site_assets SET name=$2, status=$3, notes=$4, updated_at=$5 WHERE id=$1`,
		a.ID, a.Name, a.Status, a.Notes, a.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update site asset: %w", err)
	}
	return nil
}

func (r *AssetRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.SiteAsset, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	return scanAsset(q.QueryRow(ctx, `SELECT `+assetColumns+` FROM site_assets WHERE id=$1`, id))
}

func (r *AssetRepository) ListByTent(ctx context.Context, tentID uuid.UUID) ([]*domain.SiteAsset, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx,
		`SELECT `+assetColumns+` FROM site_assets WHERE tent_id=$1 ORDER BY local_code, id`, tentID)
	if err != nil {
		return nil, fmt.Errorf("list site assets: %w", err)
	}
	defer rows.Close()
	var out []*domain.SiteAsset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *AssetRepository) Remove(ctx context.Context, tentID uuid.UUID, localCodes []string) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	tag, err := q.Exec(ctx, "DELETE FROM site_assets WHERE tent_id = $1 AND local_code = ANY($2)", tentID, localCodes)
	if err != nil {
		return 0, fmt.Errorf("remove site assets: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func scanAsset(row scannable) (*domain.SiteAsset, error) {
	var a domain.SiteAsset
	err := row.Scan(
		&a.ID, &a.TenantID, &a.SectorID, &a.RegionID, &a.CampID, &a.TentID,
		&a.Kind, &a.LocalCode, &a.Name, &a.PlaceCode, &a.Status, &a.Notes, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrAssetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan site asset: %w", err)
	}
	return &a, nil
}

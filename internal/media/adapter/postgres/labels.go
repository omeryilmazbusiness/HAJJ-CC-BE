package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const labelColumns = `id, tenant_id, purpose, subject_kind, subject_id, token, place_code, label_text,
	payload_url, object_key, sector_id, region_id, camp_id, tent_id, asset_id, created_by, created_at, revoked_at,
	access_mode, strict_code`

// LabelRepository stores QR labels.
type LabelRepository struct{ db *pg.DB }

func NewLabelRepository(db *pg.DB) *LabelRepository { return &LabelRepository{db: db} }

func (r *LabelRepository) Insert(ctx context.Context, l *domain.QRLabel) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	mode := l.AccessMode
	if mode == "" {
		mode = domain.AccessActive
	}
	_, err = q.Exec(ctx, `INSERT INTO qr_labels (`+labelColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		l.ID, l.TenantID, l.Purpose, l.SubjectKind, l.SubjectID, l.Token, l.PlaceCode, l.LabelText,
		l.PayloadURL, l.ObjectKey, nullUUID(l.SectorID), nullUUID(l.RegionID), nullUUID(l.CampID),
		nullUUID(l.TentID), nullUUID(l.AssetID), l.CreatedBy, l.CreatedAt, l.RevokedAt,
		mode, l.StrictCode,
	)
	if err != nil {
		return fmt.Errorf("insert qr label: %w", err)
	}
	return nil
}

func (r *LabelRepository) Update(ctx context.Context, l *domain.QRLabel) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	mode := l.AccessMode
	if mode == "" {
		mode = domain.AccessActive
	}
	_, err = q.Exec(ctx, `UPDATE qr_labels SET revoked_at=$2, access_mode=$3, strict_code=$4 WHERE id=$1`,
		l.ID, l.RevokedAt, mode, l.StrictCode)
	if err != nil {
		return fmt.Errorf("update qr label: %w", err)
	}
	return nil
}

func (r *LabelRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.QRLabel, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	return scanLabel(q.QueryRow(ctx, `SELECT `+labelColumns+` FROM qr_labels WHERE id=$1`, id))
}

func (r *LabelRepository) FindActive(ctx context.Context, purpose string, subjectID uuid.UUID) (*domain.QRLabel, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	return scanLabel(q.QueryRow(ctx,
		`SELECT `+labelColumns+` FROM qr_labels
		 WHERE purpose=$1 AND subject_id=$2 AND revoked_at IS NULL`, purpose, subjectID))
}

func (r *LabelRepository) ListByTent(ctx context.Context, tentID uuid.UUID) ([]*domain.QRLabel, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx,
		`SELECT `+labelColumns+` FROM qr_labels WHERE tent_id=$1 ORDER BY created_at, id`, tentID)
	if err != nil {
		return nil, fmt.Errorf("list qr labels: %w", err)
	}
	defer rows.Close()
	var out []*domain.QRLabel
	for rows.Next() {
		l, err := scanLabel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

var labelPath = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "camp_id", Tent: "tent_id"}

// inUse holds for the labels that a place or thing is known by.
const inUse = "revoked_at IS NULL AND purpose <> 'tent_sofa' AND "

func (r *LabelRepository) ListCodes(ctx context.Context, visible scope.Set) ([]app.QRCode, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var args []any
	where := pg.Covered(visible, labelPath, &args)
	rows, err := q.Query(ctx, `SELECT place_code, created_at FROM qr_labels WHERE `+inUse+where+` ORDER BY place_code`, args...)
	if err != nil {
		return nil, fmt.Errorf("list qr codes: %w", err)
	}
	codes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[app.QRCode])
	if err != nil {
		return nil, fmt.Errorf("list qr codes: %w", err)
	}
	return codes, nil
}

func (r *LabelRepository) FindByCodes(ctx context.Context, visible scope.Set, codes []string) ([]*domain.QRLabel, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	args := []any{codes}
	where := pg.Covered(visible, labelPath, &args)
	rows, err := q.Query(ctx, `SELECT `+labelColumns+` FROM qr_labels WHERE place_code = ANY($1) AND `+inUse+where+` ORDER BY place_code`, args...)
	if err != nil {
		return nil, fmt.Errorf("find qr labels by code: %w", err)
	}
	labels, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.QRLabel, error) { return scanLabel(row) })
	if err != nil {
		return nil, fmt.Errorf("find qr labels by code: %w", err)
	}
	return labels, nil
}

// PeekByToken uses the SECURITY DEFINER helper so resolve works without X-Tenant.
func (r *LabelRepository) PeekByToken(ctx context.Context, token string) (*domain.QRLabel, error) {
	row := r.db.Querier(ctx).QueryRow(ctx, `SELECT id, tenant_id, purpose, subject_kind, subject_id, place_code, label_text,
		payload_url, object_key, sector_id, region_id, camp_id, tent_id, asset_id, created_at, revoked_at,
		access_mode, strict_code
		FROM app_peek_qr_label($1)`, token)
	var l domain.QRLabel
	var sector, region, camp, tent, asset *uuid.UUID
	var revoked *time.Time
	err := row.Scan(
		&l.ID, &l.TenantID, &l.Purpose, &l.SubjectKind, &l.SubjectID, &l.PlaceCode, &l.LabelText,
		&l.PayloadURL, &l.ObjectKey, &sector, &region, &camp, &tent, &asset, &l.CreatedAt, &revoked,
		&l.AccessMode, &l.StrictCode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrQRNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("peek qr label: %w", err)
	}
	l.Token = token
	l.SectorID = derefUUID(sector)
	l.RegionID = derefUUID(region)
	l.CampID = derefUUID(camp)
	l.TentID = derefUUID(tent)
	l.AssetID = derefUUID(asset)
	l.RevokedAt = revoked
	if l.AccessMode == "" {
		l.AccessMode = domain.AccessActive
	}
	return &l, nil
}

type scannable interface {
	Scan(dest ...any) error
}

func scanLabel(row scannable) (*domain.QRLabel, error) {
	var l domain.QRLabel
	var sector, region, camp, tent, asset *uuid.UUID
	var revoked *time.Time
	err := row.Scan(
		&l.ID, &l.TenantID, &l.Purpose, &l.SubjectKind, &l.SubjectID, &l.Token, &l.PlaceCode, &l.LabelText,
		&l.PayloadURL, &l.ObjectKey, &sector, &region, &camp, &tent, &asset, &l.CreatedBy, &l.CreatedAt, &revoked,
		&l.AccessMode, &l.StrictCode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrQRNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan qr label: %w", err)
	}
	l.SectorID = derefUUID(sector)
	l.RegionID = derefUUID(region)
	l.CampID = derefUUID(camp)
	l.TentID = derefUUID(tent)
	l.AssetID = derefUUID(asset)
	l.RevokedAt = revoked
	if l.AccessMode == "" {
		l.AccessMode = domain.AccessActive
	}
	return &l, nil
}

func nullUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

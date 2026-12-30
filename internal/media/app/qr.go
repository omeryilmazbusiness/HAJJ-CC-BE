package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Transactor runs tenant-scoped work.
type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

// LabelStore persists QR labels.
type LabelStore interface {
	Insert(ctx context.Context, l *domain.QRLabel) error
	Update(ctx context.Context, l *domain.QRLabel) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.QRLabel, error)
	FindActive(ctx context.Context, purpose string, subjectID uuid.UUID) (*domain.QRLabel, error)
	ListByTent(ctx context.Context, tentID uuid.UUID) ([]*domain.QRLabel, error)
	PeekByToken(ctx context.Context, token string) (*domain.QRLabel, error)
	ListCodes(ctx context.Context, visible scope.Set) ([]QRCode, error)
	FindByCodes(ctx context.Context, visible scope.Set, codes []string) ([]*domain.QRLabel, error)
}

// QRCode says that a place or thing has a label, and since when.
type QRCode struct {
	PlaceCode string
	CreatedAt time.Time
}

// MaxCodes bounds how many labels are looked up at once.
const MaxCodes = 100

// AssetStore persists site assets.
type AssetStore interface {
	Insert(ctx context.Context, a *domain.SiteAsset) error
	Update(ctx context.Context, a *domain.SiteAsset) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.SiteAsset, error)
	ListByTent(ctx context.Context, tentID uuid.UUID) ([]*domain.SiteAsset, error)
	// Remove deletes the things with these codes and their labels, and says how many there were.
	Remove(ctx context.Context, tentID uuid.UUID, localCodes []string) (int, error)
}

// PlaceDirectory loads coded place snapshots for QR issuance (ported from topology).
type PlaceDirectory interface {
	TentPlace(ctx context.Context, tentID uuid.UUID) (domain.PlaceRef, scope.Path, error)
	CampPlace(ctx context.Context, campID uuid.UUID) (domain.PlaceRef, scope.Path, error)
	RegionPlace(ctx context.Context, regionID uuid.UUID) (domain.PlaceRef, scope.Path, error)
	SectorPlace(ctx context.Context, sectorID uuid.UUID) (domain.PlaceRef, scope.Path, error)
}

// QRRenderer turns a payload string into a PNG label image.
type QRRenderer interface {
	PNG(payload string) ([]byte, error)
}

// QRService issues, revokes and resolves location-aware QR labels.
type QRService struct {
	tx          Transactor
	labels      LabelStore
	assets      AssetStore
	places      PlaceDirectory
	store       Store
	render      QRRenderer
	publicBase  string
	downloadTTL time.Duration
	now         func() time.Time
	newID       func() (uuid.UUID, error)
}

// NewQRService wires QR use cases.
func NewQRService(
	tx Transactor, labels LabelStore, assets AssetStore, places PlaceDirectory,
	store Store, render QRRenderer, publicBase string, downloadTTL time.Duration,
	now func() time.Time,
) *QRService {
	if now == nil {
		now = time.Now
	}
	if downloadTTL <= 0 {
		downloadTTL = 15 * time.Minute
	}
	return &QRService{
		tx: tx, labels: labels, assets: assets, places: places, store: store, render: render,
		publicBase: publicBase, downloadTTL: downloadTTL, now: now, newID: uuid.NewV7,
	}
}

// EnsureTentLabels creates tent_entry (+ tent_sofa when applicable) if missing.
func (s *QRService) EnsureTentLabels(ctx context.Context, tentID uuid.UUID) ([]*domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		place, path, err := s.places.TentPlace(ctx, tentID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		for _, purpose := range domain.DefaultTentPurposes(place.Audience, place.Category) {
			label, err := s.ensureOne(ctx, actor, purpose, place, uuid.Nil)
			if err != nil {
				return err
			}
			out = append(out, label)
		}
		return nil
	})
	return out, err
}

// EnsureCampLabel creates camp_ops if missing.
func (s *QRService) EnsureCampLabel(ctx context.Context, campID uuid.UUID) (*domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var out *domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		place, path, err := s.places.CampPlace(ctx, campID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		out, err = s.ensureOne(ctx, actor, domain.PurposeCampOps, place, uuid.Nil)
		return err
	})
	return out, err
}

// IssuePlaceLabel issues the label of a region, sector or camp on demand
// (never auto), and a new one for a thing whose label was revoked.
func (s *QRService) IssuePlaceLabel(ctx context.Context, purpose string, subjectID uuid.UUID) (*domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var out *domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var place domain.PlaceRef
		var path scope.Path
		assetID := uuid.Nil
		switch purpose {
		case domain.PurposeAsset:
			var asset *domain.SiteAsset
			if asset, err = s.assets.FindByID(ctx, subjectID); err == nil {
				assetID = asset.ID
				place, path, err = s.places.TentPlace(ctx, asset.TentID)
			}
		case domain.PurposeRegionOps:
			place, path, err = s.places.RegionPlace(ctx, subjectID)
		case domain.PurposeSectorOps:
			place, path, err = s.places.SectorPlace(ctx, subjectID)
		case domain.PurposeCampOps:
			place, path, err = s.places.CampPlace(ctx, subjectID)
		default:
			return domain.ErrQRInvalid.WithFields(map[string]string{"purpose": "use the ensure endpoint for tents"})
		}
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		out, err = s.ensureOne(ctx, actor, purpose, place, assetID)
		return err
	})
	return out, err
}

// CreateAsset registers equipment under a tent and issues its QR.
func (s *QRService) CreateAsset(ctx context.Context, tentID uuid.UUID, kind, localCode, name, notes string) (*domain.SiteAsset, *domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, nil, err
	}
	assetID, err := s.newID()
	if err != nil {
		return nil, nil, err
	}
	var asset *domain.SiteAsset
	var label *domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		place, path, err := s.places.TentPlace(ctx, tentID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		asset, err = domain.NewSiteAsset(assetID, actor.TenantID, place, kind, localCode, name, notes, s.now())
		if err != nil {
			return err
		}
		if err := s.assets.Insert(ctx, asset); err != nil {
			return err
		}
		label, err = s.ensureOne(ctx, actor, domain.PurposeAsset, place, asset.ID)
		return err
	})
	return asset, label, err
}

// uploadsAtOnce is how many label images one import stores side by side.
const uploadsAtOnce = 16

// AssetWithLabel is a new asset and its QR.
type AssetWithLabel struct {
	Asset *domain.SiteAsset
	Label *domain.QRLabel
}

// ImportAssets registers many assets under a tent and issues their QRs: all
// of them, or none.
func (s *QRService) ImportAssets(ctx context.Context, tentID uuid.UUID, rows []domain.AssetInput) ([]AssetWithLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var place domain.PlaceRef
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var path scope.Path
		var err error
		if place, path, err = s.places.TentPlace(ctx, tentID); err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	assets, err := domain.NewSiteAssets(actor.TenantID, place, rows, s.newID, s.now())
	if err != nil {
		return nil, err
	}
	out := make([]AssetWithLabel, len(assets))
	// The images are stored before the transaction, so that no database
	// connection waits for them. One left behind by a refused import is unused.
	group, uploads := errgroup.WithContext(ctx)
	group.SetLimit(uploadsAtOnce)
	for i, asset := range assets {
		label, err := s.newLabel(actor, domain.PurposeAsset, place, asset)
		if err != nil {
			return nil, err
		}
		out[i] = AssetWithLabel{Asset: asset, Label: label}
		group.Go(func() error { return s.storeImage(uploads, label) })
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		for _, row := range out {
			if err := s.assets.Insert(ctx, row.Asset); err != nil {
				return err
			}
			if err := s.labels.Insert(ctx, row.Label); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MaxRemoved bounds how many things leave a tent at once.
const MaxRemoved = 1000

// RemoveAssets takes things out of a tent. Their stickers stop working. A
// code nothing in the tent carries is passed over, so that a removal can be
// repeated.
func (s *QRService) RemoveAssets(ctx context.Context, tentID uuid.UUID, localCodes []string) (int, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return 0, err
	}
	if len(localCodes) == 0 || len(localCodes) > MaxRemoved {
		return 0, domain.ErrAssetInvalid.WithFields(map[string]string{"local_codes": fmt.Sprintf("must hold between 1 and %d codes", MaxRemoved)})
	}
	removed := 0
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		_, path, err := s.places.TentPlace(ctx, tentID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		removed, err = s.assets.Remove(ctx, tentID, localCodes)
		return err
	})
	return removed, err
}

// ListAssets returns equipment in a tent the caller can see.
func (s *QRService) ListAssets(ctx context.Context, tentID uuid.UUID) ([]*domain.SiteAsset, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.SiteAsset
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		place, path, err := s.places.TentPlace(ctx, tentID)
		if err != nil {
			return err
		}
		_ = place
		if !actor.CanIn(authz.TopologyManage, path) && !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TaskReadSubtree, path) {
			return scope.ErrOutOfScope
		}
		rows, err = s.assets.ListByTent(ctx, tentID)
		return err
	})
	return rows, err
}

// ListTentLabels returns QR labels for a tent (entry/sofa/assets).
func (s *QRService) ListTentLabels(ctx context.Context, tentID uuid.UUID) ([]*domain.QRLabel, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		_, path, err := s.places.TentPlace(ctx, tentID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.TopologyManage, path) && !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TaskReadSubtree, path) {
			return scope.ErrOutOfScope
		}
		rows, err = s.labels.ListByTent(ctx, tentID)
		return err
	})
	return rows, err
}

// ListCodes returns the codes of all labels in use that the caller may see.
func (s *QRService) ListCodes(ctx context.Context) ([]QRCode, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var out []QRCode
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		out, err = s.labels.ListCodes(ctx, actor.Scope())
		return err
	})
	return out, err
}

// FindByCodes returns the labels in use with these codes. A code without a
// label is left out. Of a tent it is the label at the entrance.
func (s *QRService) FindByCodes(ctx context.Context, codes []string) ([]*domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	if len(codes) == 0 || len(codes) > MaxCodes {
		return nil, domain.ErrQRInvalid
	}
	var out []*domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		out, err = s.labels.FindByCodes(ctx, actor.Scope(), codes)
		return err
	})
	return out, err
}

// GetLabel returns one label in the caller's tenant.
func (s *QRService) GetLabel(ctx context.Context, id uuid.UUID) (*domain.QRLabel, string, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, "", err
	}
	var label *domain.QRLabel
	var download string
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		l, err := s.labels.FindByID(ctx, id)
		if err != nil {
			return err
		}
		label = l
		if s.store != nil && l.ObjectKey != "" {
			get, err := s.store.PresignGetURL(ctx, l.ObjectKey, s.downloadTTL)
			if err != nil {
				return err
			}
			download = get.URL
		}
		return nil
	})
	return label, download, err
}

// RevokeLabel marks a label revoked (sticker remains but resolve reports revoked).
func (s *QRService) RevokeLabel(ctx context.Context, id uuid.UUID) (*domain.QRLabel, error) {
	actor, err := requireQRManager(ctx)
	if err != nil {
		return nil, err
	}
	var out *domain.QRLabel
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		l, err := s.labels.FindByID(ctx, id)
		if err != nil {
			return err
		}
		path := scope.Path{SectorID: l.SectorID, RegionID: l.RegionID, CampID: l.CampID, TentID: l.TentID}
		if !actor.CanIn(authz.QRManage, path) && !actor.CanIn(authz.TopologyManage, path) {
			return apperr.Forbidden("forbidden", "Missing permission qr.manage.")
		}
		if !l.Active() {
			out = l
			return nil
		}
		now := s.now().UTC()
		l.RevokedAt = &now
		if err := s.labels.Update(ctx, l); err != nil {
			return err
		}
		out = l
		return nil
	})
	return out, err
}

// ResolvedQR is the public scan response.
type ResolvedQR struct {
	Label      *domain.QRLabel
	Asset      *domain.SiteAsset
	Revoked    bool
	Breadcrumb []string
	// CampName is the camp number as people write it, such as 21/56; the code leaves the slash out.
	CampName string
	// Things is what stands in the tent, when the label is that of a tent.
	Things []ThingCount
}

// ThingCount says how many things with the same code letters stand in a tent.
type ThingCount struct {
	Code  string // the letters in front of the number, such as AC
	Count int
}

// Resolve looks up a scan token without requiring X-Tenant.
func (s *QRService) Resolve(ctx context.Context, token string) (*ResolvedQR, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, domain.ErrQRNotFound
	}
	label, err := s.labels.PeekByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	out := &ResolvedQR{Label: label, Revoked: !label.Active(), Breadcrumb: breadcrumb(label)}
	if !label.Active() || label.CampID == uuid.Nil {
		return out, nil
	}
	err = s.tx.WithinTenantTx(ctx, label.TenantID, func(ctx context.Context) error {
		camp, _, err := s.places.CampPlace(ctx, label.CampID)
		if err != nil {
			return err
		}
		out.CampName = camp.Name
		switch {
		case label.AssetID != uuid.Nil:
			out.Asset, err = s.assets.FindByID(ctx, label.AssetID)
		case label.TentID != uuid.Nil:
			var all []*domain.SiteAsset
			all, err = s.assets.ListByTent(ctx, label.TentID)
			out.Things = countThings(all)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// countThings keeps the order in which the kinds first appear.
func countThings(all []*domain.SiteAsset) []ThingCount {
	at, out := map[string]int{}, []ThingCount{}
	for _, a := range all {
		code, _, _ := strings.Cut(a.LocalCode, "-")
		i, ok := at[code]
		if !ok {
			i = len(out)
			at[code] = i
			out = append(out, ThingCount{Code: code})
		}
		out[i].Count++
	}
	return out
}

func (s *QRService) ensureOne(ctx context.Context, actor authz.Principal, purpose string, place domain.PlaceRef, assetID uuid.UUID) (*domain.QRLabel, error) {
	subjectID := domain.SubjectIDForPurpose(purpose, place, assetID)
	if subjectID == uuid.Nil {
		return nil, domain.ErrQRInvalid
	}
	if existing, err := s.labels.FindActive(ctx, purpose, subjectID); err == nil {
		return existing, nil
	} else if apperr.KindOf(err) != apperr.KindNotFound {
		return nil, err
	}

	var asset *domain.SiteAsset
	if purpose == domain.PurposeAsset {
		var err error
		if asset, err = s.assets.FindByID(ctx, assetID); err != nil {
			return nil, err
		}
	}
	label, err := s.newLabel(actor, purpose, place, asset)
	if err != nil {
		return nil, err
	}
	if err := s.storeImage(ctx, label); err != nil {
		return nil, err
	}
	if err := s.labels.Insert(ctx, label); err != nil {
		return nil, err
	}
	return label, nil
}

// newLabel builds the label of a place, or of an asset when one is given.
func (s *QRService) newLabel(actor authz.Principal, purpose string, place domain.PlaceRef, asset *domain.SiteAsset) (*domain.QRLabel, error) {
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	token, err := domain.NewScanToken()
	if err != nil {
		return nil, err
	}
	assetID, assetPlace, name := uuid.Nil, "", place.Name
	if asset != nil {
		assetID, assetPlace, name = asset.ID, asset.PlaceCode, asset.Name
		place.SectorID, place.RegionID, place.CampID, place.TentID = asset.SectorID, asset.RegionID, asset.CampID, asset.TentID
	}
	placeCode := domain.PlaceCodeForPurpose(purpose, place, assetPlace)
	label, err := domain.BuildQRLabel(id, actor.TenantID, domain.SubjectIDForPurpose(purpose, place, assetID), actor.UserID, purpose,
		place, assetID, token, placeCode, domain.LabelTextFor(purpose, placeCode, name), s.now())
	if err != nil {
		return nil, err
	}
	label.PayloadURL = domain.PayloadURL(s.publicBase, token)
	label.ObjectKey = domain.QRLabelKey(actor.TenantID, id)
	return label, nil
}

// storeImage draws the QR and keeps it in the bucket.
func (s *QRService) storeImage(ctx context.Context, label *domain.QRLabel) error {
	if s.render == nil {
		return fmt.Errorf("qr renderer is not configured")
	}
	png, err := s.render.PNG(label.PayloadURL)
	if err != nil {
		return fmt.Errorf("render qr: %w", err)
	}
	if s.store == nil {
		return nil
	}
	return s.store.Put(ctx, PutRequest{
		Key: label.ObjectKey, ContentType: "image/png",
		Body: bytes.NewReader(png), Size: int64(len(png)),
	})
}

func breadcrumb(l *domain.QRLabel) []string {
	parts := strings.Split(l.PlaceCode, "/")
	head := strings.Split(parts[0], "-")
	out := make([]string, 0, len(head)+1)
	out = append(out, head...)
	if len(parts) > 1 {
		out = append(out, parts[1])
	}
	return out
}

func requireQRManager(ctx context.Context) (authz.Principal, error) {
	actor, err := caller(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	if actor.Can(authz.QRManage) || actor.Can(authz.TopologyManage) {
		return actor, nil
	}
	return authz.Principal{}, apperr.Forbidden("forbidden", "Missing permission qr.manage.")
}

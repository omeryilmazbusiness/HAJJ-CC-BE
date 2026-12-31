package app_test

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestEnsureTentLabelsIdempotentAndAssetLocation(t *testing.T) {
	tenant := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	tentID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	actor := authz.NewPrincipal(uuid.New(), tenant, uuid.New(), []authz.Grant{{
		RoleID: uuid.New(), Level: 10, Kind: scope.Company,
		Permissions: []authz.Permission{authz.QRManage},
	}})
	ctx := authz.With(context.Background(), actor)

	labels := &memLabels{}
	assets := &memAssets{}
	places := &fixedPlaces{ref: domain.PlaceRef{
		SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: tentID,
		SectorCode: "ARF", RegionCode: "IRQ", CampNumber: 1,
		TentCode: "ARF-IRQ-C01-T001", CampCode: "ARF-IRQ-C01",
		Name: "Tent 1", Audience: "private", Category: "pilgrim_accommodation",
	}}
	store := &memStore{}
	svc := app.NewQRService(&memTx{}, labels, assets, places, store, renderer{}, "https://app.example", time.Minute, time.Now)

	first, err := svc.EnsureTentLabels(ctx, tentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 {
		t.Fatalf("want entry+sofa, got %d", len(first))
	}
	second, err := svc.EnsureTentLabels(ctx, tentID)
	if err != nil {
		t.Fatal(err)
	}
	if first[0].ID != second[0].ID || first[1].ID != second[1].ID {
		t.Fatal("ensure must be idempotent")
	}
	if store.puts.Load() < 2 {
		t.Fatalf("expected png puts, got %d", store.puts.Load())
	}

	asset, label, err := svc.CreateAsset(ctx, tentID, domain.AssetACUnit, "AC-01", "AC unit 1", "")
	if err != nil {
		t.Fatal(err)
	}
	if asset.PlaceCode != "ARF-IRQ-C01-T001/AC-01" {
		t.Fatalf("place code %q", asset.PlaceCode)
	}
	if label.Purpose != domain.PurposeAsset || label.PlaceCode != asset.PlaceCode {
		t.Fatalf("label %+v", label)
	}
	defer func() {
		if _, err := svc.RemoveAssets(ctx, tentID, nil); err == nil {
			t.Error("removing nothing must be refused")
		}
		if n, err := svc.RemoveAssets(ctx, tentID, []string{"AC-01", "AC-02"}); err != nil || n != 1 {
			t.Errorf("removed %d, %v", n, err)
		}
		if left, err := svc.ListAssets(ctx, tentID); err != nil || len(left) != 0 {
			t.Errorf("left %v, %v", left, err)
		}
	}()
	resolved, err := svc.Resolve(ctx, label.Token)
	if err != nil || resolved.Revoked || resolved.Asset == nil {
		t.Fatalf("resolve: %+v %v", resolved, err)
	}
	if resolved.Label.PlaceCode != "ARF-IRQ-C01-T001/AC-01" {
		t.Fatalf("resolved %q", resolved.Label.PlaceCode)
	}

	// Somebody who looks after another camp cannot revoke it.
	other := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenant, uuid.New(), []authz.Grant{{
		RoleID: uuid.New(), Level: 40, Kind: scope.Camp, Path: scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}, Permissions: []authz.Permission{authz.QRManage},
	}}))
	if _, err := svc.RevokeLabel(other, label.ID); apperr.KindOf(err) != apperr.KindForbidden {
		t.Fatalf("revoked elsewhere: %v", err)
	}
	if _, err := svc.RevokeLabel(ctx, label.ID); err != nil {
		t.Fatal(err)
	}
	if old, err := svc.Resolve(ctx, label.Token); err != nil || !old.Revoked {
		t.Fatalf("the old sticker still works: %+v %v", old, err)
	}
	fresh, err := svc.IssuePlaceLabel(ctx, domain.PurposeAsset, asset.ID)
	if err != nil || fresh.ID == label.ID || fresh.Token == label.Token || fresh.PlaceCode != asset.PlaceCode {
		t.Fatalf("a new label: %+v %v", fresh, err)
	}
	if again, err := svc.IssuePlaceLabel(ctx, domain.PurposeAsset, asset.ID); err != nil || again.ID != fresh.ID {
		t.Fatalf("asked twice: %+v %v", again, err)
	}
}

func TestImportAssetsIsAllOrNothing(t *testing.T) {
	tenant, tentID := uuid.New(), uuid.New()
	ctx := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenant, uuid.New(), []authz.Grant{{
		RoleID: uuid.New(), Level: 10, Kind: scope.Company, Permissions: []authz.Permission{authz.QRManage},
	}}))
	labels, assets, store := &memLabels{}, &memAssets{}, &memStore{}
	places := &fixedPlaces{ref: domain.PlaceRef{
		SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: tentID,
		TentCode: "ARF-IRQ-C01-T001", Name: "Tent 1", Audience: "private",
	}}
	svc := app.NewQRService(&memTx{}, labels, assets, places, store, renderer{}, "https://app.example", time.Minute, time.Now)

	_, err := svc.ImportAssets(ctx, tentID, []domain.AssetInput{
		{Kind: domain.AssetPowerSocket, LocalCode: "SK-01", Name: "Power socket 01"},
		{Kind: "lamp", LocalCode: "LED-01", Name: "Ceiling light 01"},
		{Kind: domain.AssetPowerSocket, LocalCode: "sk-01", Name: "Power socket 01"},
	})
	problem, ok := apperr.As(err)
	if !ok || problem.Fields["assets[1].kind"] == "" || problem.Fields["assets[2].local_code"] == "" || len(problem.Fields) != 2 {
		t.Fatalf("problems %+v", err)
	}
	if len(assets.byID) != 0 || store.puts.Load() != 0 {
		t.Fatal("a refused import must store nothing")
	}

	made, err := svc.ImportAssets(ctx, tentID, []domain.AssetInput{
		{Kind: domain.AssetPowerSocket, LocalCode: "SK-01", Name: "Power socket 01"},
		{Kind: domain.AssetCeilingLight, LocalCode: "LED-01", Name: "Ceiling light 01"},
	})
	if err != nil || len(made) != 2 || len(labels.byID) != 2 || store.puts.Load() != 2 {
		t.Fatalf("import: %d made, %v", len(made), err)
	}
	l := made[1].Label
	if l.PlaceCode != "ARF-IRQ-C01-T001/LED-01" || l.SubjectID != made[1].Asset.ID || l.TentID != tentID || !strings.HasPrefix(l.PayloadURL, "https://app.example/q/") {
		t.Fatalf("label %+v", l)
	}
}

type memTx struct{}

func (memTx) WithinTenantTx(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	return fn(ctx)
}

type fixedPlaces struct{ ref domain.PlaceRef }

func (f *fixedPlaces) TentPlace(context.Context, uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	return f.ref, scope.Path{SectorID: f.ref.SectorID, RegionID: f.ref.RegionID, CampID: f.ref.CampID, TentID: f.ref.TentID}, nil
}
func (f *fixedPlaces) CampPlace(context.Context, uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	return f.ref, scope.Path{SectorID: f.ref.SectorID, RegionID: f.ref.RegionID, CampID: f.ref.CampID}, nil
}
func (f *fixedPlaces) RegionPlace(context.Context, uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	return f.ref, scope.Path{SectorID: f.ref.SectorID, RegionID: f.ref.RegionID}, nil
}
func (f *fixedPlaces) SectorPlace(context.Context, uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	return f.ref, scope.Path{SectorID: f.ref.SectorID}, nil
}

type memLabels struct {
	byID    map[uuid.UUID]*domain.QRLabel
	active  map[string]*domain.QRLabel
	byToken map[string]*domain.QRLabel
	byTent  map[uuid.UUID][]*domain.QRLabel
}

func (m *memLabels) Insert(_ context.Context, l *domain.QRLabel) error {
	if m.byID == nil {
		m.byID, m.active, m.byToken, m.byTent = map[uuid.UUID]*domain.QRLabel{}, map[string]*domain.QRLabel{}, map[string]*domain.QRLabel{}, map[uuid.UUID][]*domain.QRLabel{}
	}
	cp := *l
	m.byID[l.ID] = &cp
	m.active[l.Purpose+l.SubjectID.String()] = &cp
	m.byToken[l.Token] = &cp
	if l.TentID != uuid.Nil {
		m.byTent[l.TentID] = append(m.byTent[l.TentID], &cp)
	}
	return nil
}
func (m *memLabels) Update(_ context.Context, l *domain.QRLabel) error {
	cp := *l
	m.byID[l.ID] = &cp
	m.byToken[l.Token] = &cp
	if l.RevokedAt != nil {
		delete(m.active, l.Purpose+l.SubjectID.String())
	}
	return nil
}
func (m *memLabels) FindByID(_ context.Context, id uuid.UUID) (*domain.QRLabel, error) {
	if l := m.byID[id]; l != nil {
		cp := *l
		return &cp, nil
	}
	return nil, domain.ErrQRNotFound
}
func (m *memLabels) FindActive(_ context.Context, purpose string, subjectID uuid.UUID) (*domain.QRLabel, error) {
	if l := m.active[purpose+subjectID.String()]; l != nil {
		cp := *l
		return &cp, nil
	}
	return nil, domain.ErrQRNotFound
}
func (m *memLabels) ListCodes(context.Context, scope.Set) ([]app.QRCode, error) { return nil, nil }

func (m *memLabels) FindByCodes(context.Context, scope.Set, []string) ([]*domain.QRLabel, error) {
	return nil, nil
}

func (m *memLabels) ListByTent(_ context.Context, tentID uuid.UUID) ([]*domain.QRLabel, error) {
	return m.byTent[tentID], nil
}
func (m *memLabels) PeekByToken(_ context.Context, token string) (*domain.QRLabel, error) {
	if l := m.byToken[token]; l != nil {
		cp := *l
		return &cp, nil
	}
	return nil, domain.ErrQRNotFound
}

type memAssets struct {
	byID   map[uuid.UUID]*domain.SiteAsset
	byTent map[uuid.UUID][]*domain.SiteAsset
}

func (m *memAssets) Insert(_ context.Context, a *domain.SiteAsset) error {
	if m.byID == nil {
		m.byID, m.byTent = map[uuid.UUID]*domain.SiteAsset{}, map[uuid.UUID][]*domain.SiteAsset{}
	}
	cp := *a
	m.byID[a.ID] = &cp
	m.byTent[a.TentID] = append(m.byTent[a.TentID], &cp)
	return nil
}
func (m *memAssets) Update(_ context.Context, a *domain.SiteAsset) error {
	cp := *a
	m.byID[a.ID] = &cp
	return nil
}
func (m *memAssets) FindByID(_ context.Context, id uuid.UUID) (*domain.SiteAsset, error) {
	if a := m.byID[id]; a != nil {
		cp := *a
		return &cp, nil
	}
	return nil, domain.ErrAssetNotFound
}
func (m *memAssets) ListByTent(_ context.Context, tentID uuid.UUID) ([]*domain.SiteAsset, error) {
	return m.byTent[tentID], nil
}
func (m *memAssets) Remove(_ context.Context, tentID uuid.UUID, codes []string) (int, error) {
	before := len(m.byTent[tentID])
	m.byTent[tentID] = slices.DeleteFunc(m.byTent[tentID], func(a *domain.SiteAsset) bool { return slices.Contains(codes, a.LocalCode) })
	return before - len(m.byTent[tentID]), nil
}

type memStore struct{ puts atomic.Int64 }

func (m *memStore) PresignPutURL(context.Context, string, string, int64, time.Duration) (app.PresignPut, error) {
	return app.PresignPut{}, nil
}
func (m *memStore) PresignGetURL(context.Context, string, time.Duration) (app.PresignGet, error) {
	return app.PresignGet{URL: "https://example/get"}, nil
}
func (m *memStore) Head(context.Context, string) (bool, string, int64, error) {
	return true, "image/png", 1, nil
}
func (m *memStore) Put(_ context.Context, req app.PutRequest) error {
	m.puts.Add(1)
	_, _ = io.Copy(io.Discard, req.Body)
	return nil
}
func (m *memStore) Get(context.Context, string) (io.ReadCloser, string, int64, error) {
	return io.NopCloser(bytes.NewReader(nil)), "image/jpeg", 0, nil
}
func (m *memStore) Copy(context.Context, string, string) error { return nil }
func (m *memStore) Delete(context.Context, string) error       { return nil }

type renderer struct{}

func (renderer) PNG(payload string) ([]byte, error) {
	return bytes.Repeat([]byte(payload[:1]), 8), nil
}

package domain

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// QR purposes — what the sticker is for.
const (
	PurposeTentEntry = "tent_entry"
	PurposeTentSofa  = "tent_sofa"
	PurposeCampOps   = "camp_ops"
	PurposeRegionOps = "region_ops"
	PurposeSectorOps = "sector_ops"
	PurposeAsset     = "asset"
)

// QR subject kinds — what entity the sticker points at.
const (
	SubjectSector = "sector"
	SubjectRegion = "region"
	SubjectCamp   = "camp"
	SubjectTent   = "tent"
	SubjectAsset  = "asset"
)

// Site asset kinds (individual equipment, not contractor packages).
const (
	AssetACUnit           = "ac_unit"
	AssetElectricalPanel  = "electrical_panel"
	AssetFireExtinguisher = "fire_extinguisher"
	AssetWaterPoint       = "water_point"
	AssetRestroomFixture  = "restroom_fixture"
	AssetFurnitureUnit    = "furniture_unit"
	AssetPowerSocket      = "power_socket"
	AssetCeilingLight     = "ceiling_light"
	AssetSmokeDetector    = "smoke_detector"
	AssetScreen           = "screen"
	AssetSpeaker          = "speaker"
	AssetFan              = "fan"
	AssetMosquitoTrap     = "mosquito_trap"
	AssetFridge           = "fridge"
	AssetCooker           = "cooker"
	AssetOther            = "other"
)

const (
	AssetStatusActive  = "active"
	AssetStatusRetired = "retired"
)

// PlaceRef is the coded address of a place used when composing QR labels.
type PlaceRef struct {
	SectorID   uuid.UUID
	RegionID   uuid.UUID
	CampID     uuid.UUID
	TentID     uuid.UUID
	SectorCode string
	RegionCode string
	CampNumber int
	TentCode   string // full tent code when subject is tent/asset
	CampCode   string // sector-region-Cnn
	Name       string
	Audience   string // private|public for tents
	Category   string
}

// ComposeCampCode builds ARF-IRQ-C01.
func ComposeCampCode(sectorCode, regionCode string, campNumber int) string {
	return fmt.Sprintf("%s-%s-C%02d",
		strings.ToUpper(strings.TrimSpace(sectorCode)),
		strings.ToUpper(strings.TrimSpace(regionCode)),
		campNumber)
}

// ComposeAssetPlaceCode builds ARF-IRQ-C01-T010/AC-01.
func ComposeAssetPlaceCode(tentCode, localCode string) string {
	return strings.ToUpper(strings.TrimSpace(tentCode)) + "/" + strings.ToUpper(strings.TrimSpace(localCode))
}

// Access modes for anonymous reporting (REVOKED is RevokedAt set).
const (
	AccessActive  = "active"
	AccessStrict  = "strict"
	AccessRevoked = "revoked"
)

// AllowsPublicReport is true when an active label points at least at a region
// (camp/tent/asset preferred). Sector-only posters are wayfinding, not intake.
func AllowsPublicReport(l *QRLabel) bool {
	return l != nil && l.Active() && l.RegionID != uuid.Nil
}

// AccessStatus returns ACTIVE, STRICT, or REVOKED for public clients.
func AccessStatus(l *QRLabel) string {
	if l == nil || !l.Active() {
		return AccessRevoked
	}
	if strings.EqualFold(strings.TrimSpace(l.AccessMode), AccessStrict) {
		return AccessStrict
	}
	return AccessActive
}

// NewScanToken returns a high-entropy opaque token suitable as a capability URL.
func NewScanToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// QRLabel is one printable / scannable sticker.
type QRLabel struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	Purpose     string
	SubjectKind string
	SubjectID   uuid.UUID
	Token       string
	PlaceCode   string
	LabelText   string
	PayloadURL  string
	ObjectKey   string
	SectorID    uuid.UUID
	RegionID    uuid.UUID
	CampID      uuid.UUID
	TentID      uuid.UUID
	AssetID     uuid.UUID
	CreatedBy   uuid.UUID
	CreatedAt   time.Time
	RevokedAt   *time.Time
	AccessMode  string // active|strict (revoked via RevokedAt)
	StrictCode  string // required on session when AccessMode=strict
}

func (l QRLabel) Active() bool { return l.RevokedAt == nil }

// SiteAsset is one piece of equipment inside a tent.
type SiteAsset struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	SectorID  uuid.UUID
	RegionID  uuid.UUID
	CampID    uuid.UUID
	TentID    uuid.UUID
	Kind      string
	LocalCode string
	Name      string
	PlaceCode string
	Status    string
	Notes     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewSiteAsset validates and builds an asset under a tent.
func NewSiteAsset(id, tenantID uuid.UUID, place PlaceRef, kind, localCode, name, notes string, now time.Time) (*SiteAsset, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || place.TentID == uuid.Nil || place.TentCode == "" {
		return nil, ErrAssetInvalid.WithFields(map[string]string{"tent_id": "required"})
	}
	fields := map[string]string{}
	kind = strings.TrimSpace(kind)
	if !validAssetKind(kind) {
		fields["kind"] = "must be a known asset kind"
	}
	localCode, problem := cleanLocalCode(localCode)
	if problem != "" {
		fields["local_code"] = problem
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 120 {
		fields["name"] = "must be between 1 and 120 characters"
	}
	notes = strings.TrimSpace(notes)
	if utf8.RuneCountInString(notes) > 500 {
		fields["notes"] = "must be at most 500 characters"
	}
	if len(fields) > 0 {
		return nil, ErrAssetInvalid.WithFields(fields)
	}
	return &SiteAsset{
		ID: id, TenantID: tenantID,
		SectorID: place.SectorID, RegionID: place.RegionID, CampID: place.CampID, TentID: place.TentID,
		Kind: kind, LocalCode: localCode, Name: name,
		PlaceCode: ComposeAssetPlaceCode(place.TentCode, localCode),
		Status:    AssetStatusActive, Notes: notes,
		CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}, nil
}

// MaxAssetImport is how many assets one import may carry: more than any tent holds.
const MaxAssetImport = 500

// AssetInput is one row of an asset import.
type AssetInput struct {
	Kind      string
	LocalCode string
	Name      string
	Notes     string
}

// NewSiteAssets builds many assets for one tent, or reports every bad row.
func NewSiteAssets(tenantID uuid.UUID, place PlaceRef, rows []AssetInput, newID func() (uuid.UUID, error), now time.Time) ([]*SiteAsset, error) {
	if len(rows) == 0 || len(rows) > MaxAssetImport {
		return nil, ErrAssetInvalid.WithFields(map[string]string{"assets": fmt.Sprintf("must contain between 1 and %d assets", MaxAssetImport)})
	}
	assets := make([]*SiteAsset, 0, len(rows))
	fields := map[string]string{}
	seen := map[string]int{}
	for i, row := range rows {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		asset, err := NewSiteAsset(id, tenantID, place, row.Kind, row.LocalCode, row.Name, row.Notes, now)
		if err != nil {
			problem, ok := apperr.As(err)
			if !ok || len(problem.Fields) == 0 {
				return nil, err
			}
			for name, message := range problem.Fields {
				fields[fmt.Sprintf("assets[%d].%s", i, name)] = message
			}
			continue
		}
		if prev, dup := seen[asset.LocalCode]; dup {
			fields[fmt.Sprintf("assets[%d].local_code", i)] = fmt.Sprintf("duplicates assets[%d]", prev)
			continue
		}
		seen[asset.LocalCode] = i
		assets = append(assets, asset)
	}
	if len(fields) > 0 {
		return nil, ErrAssetInvalid.WithFields(fields)
	}
	return assets, nil
}

func validAssetKind(k string) bool {
	switch k {
	case AssetACUnit, AssetElectricalPanel, AssetFireExtinguisher, AssetWaterPoint,
		AssetRestroomFixture, AssetFurnitureUnit, AssetPowerSocket, AssetCeilingLight,
		AssetSmokeDetector, AssetScreen, AssetSpeaker, AssetFan, AssetMosquitoTrap,
		AssetFridge, AssetCooker, AssetOther:
		return true
	default:
		return false
	}
}

func cleanLocalCode(raw string) (string, string) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if code == "" {
		return "", "required (example AC-01)"
	}
	// A… + optional digits block: AC-01, EP-1, FE-12
	ok := false
	for i, r := range code {
		if i == 0 {
			if r < 'A' || r > 'Z' {
				return "", "must start with a letter"
			}
			continue
		}
		if r == '-' {
			ok = true
			continue
		}
		if ok {
			if r < '0' || r > '9' {
				return "", "must look like AC-01"
			}
		} else if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return "", "must look like AC-01"
		}
	}
	if !ok || !strings.Contains(code, "-") {
		return "", "must look like AC-01"
	}
	parts := strings.Split(code, "-")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || len(parts[0]) > 8 || len(parts[1]) > 3 {
		return "", "must look like AC-01"
	}
	return code, ""
}

// BuildQRLabel creates an active label for a subject. objectKey/payloadURL are set by the use case.
func BuildQRLabel(
	id, tenantID, subjectID, createdBy uuid.UUID,
	purpose string, place PlaceRef, assetID uuid.UUID,
	token, placeCode, labelText string, now time.Time,
) (*QRLabel, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || subjectID == uuid.Nil || createdBy == uuid.Nil {
		return nil, ErrQRInvalid
	}
	subjectKind, err := subjectKindFor(purpose)
	if err != nil {
		return nil, err
	}
	placeCode = strings.TrimSpace(placeCode)
	labelText = strings.TrimSpace(labelText)
	token = strings.TrimSpace(token)
	if placeCode == "" || labelText == "" || len(token) < 20 {
		return nil, ErrQRInvalid.WithFields(map[string]string{
			"place_code": "required", "label_text": "required", "token": "required",
		})
	}
	label := &QRLabel{
		ID: id, TenantID: tenantID, Purpose: purpose, SubjectKind: subjectKind, SubjectID: subjectID,
		Token: token, PlaceCode: placeCode, LabelText: labelText,
		SectorID: place.SectorID, RegionID: place.RegionID, CampID: place.CampID, TentID: place.TentID,
		AssetID: assetID, CreatedBy: createdBy, CreatedAt: now.UTC(),
	}
	return label, nil
}

func subjectKindFor(purpose string) (string, error) {
	switch purpose {
	case PurposeTentEntry, PurposeTentSofa:
		return SubjectTent, nil
	case PurposeCampOps:
		return SubjectCamp, nil
	case PurposeRegionOps:
		return SubjectRegion, nil
	case PurposeSectorOps:
		return SubjectSector, nil
	case PurposeAsset:
		return SubjectAsset, nil
	default:
		return "", ErrQRInvalid.WithFields(map[string]string{"purpose": "unknown"})
	}
}

// DefaultTentPurposes lists labels ensure should create for a tent.
func DefaultTentPurposes(audience, category string) []string {
	out := []string{PurposeTentEntry}
	if audience == "private" && category == "pilgrim_accommodation" {
		out = append(out, PurposeTentSofa)
	}
	return out
}

// LabelTextFor builds the human line printed under the QR.
func LabelTextFor(purpose, placeCode, name string) string {
	name = strings.TrimSpace(name)
	switch purpose {
	case PurposeTentEntry:
		if name != "" {
			return placeCode + " · Entry · " + name
		}
		return placeCode + " · Entry"
	case PurposeTentSofa:
		return placeCode + " · Sofa"
	case PurposeCampOps:
		if name != "" {
			return placeCode + " · Camp · " + name
		}
		return placeCode + " · Camp"
	case PurposeRegionOps:
		return placeCode + " · Region"
	case PurposeSectorOps:
		return placeCode + " · Sector"
	case PurposeAsset:
		if name != "" {
			return placeCode + " · " + name
		}
		return placeCode
	default:
		return placeCode
	}
}

// PlaceCodeForPurpose picks the code stamped on the label.
func PlaceCodeForPurpose(purpose string, place PlaceRef, assetPlaceCode string) string {
	switch purpose {
	case PurposeTentEntry, PurposeTentSofa:
		return place.TentCode
	case PurposeCampOps:
		return place.CampCode
	case PurposeRegionOps:
		return strings.ToUpper(place.SectorCode + "-" + place.RegionCode)
	case PurposeSectorOps:
		return strings.ToUpper(place.SectorCode)
	case PurposeAsset:
		return assetPlaceCode
	default:
		return ""
	}
}

// SubjectIDForPurpose picks which id is the label subject.
func SubjectIDForPurpose(purpose string, place PlaceRef, assetID uuid.UUID) uuid.UUID {
	switch purpose {
	case PurposeTentEntry, PurposeTentSofa:
		return place.TentID
	case PurposeCampOps:
		return place.CampID
	case PurposeRegionOps:
		return place.RegionID
	case PurposeSectorOps:
		return place.SectorID
	case PurposeAsset:
		return assetID
	default:
		return uuid.Nil
	}
}

// PayloadURL builds what the QR encodes.
func PayloadURL(publicBase, token string) string {
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if base == "" {
		return token
	}
	return base + "/q/" + token
}

// Errors shared by QR / asset use cases.
var (
	ErrQRInvalid     = apperr.Invalid("qr_label_invalid", "QR label data is invalid.")
	ErrQRNotFound    = apperr.NotFound("qr_label_not_found", "QR label not found.")
	ErrQRRevoked     = apperr.Conflict("qr_label_revoked", "QR label has been revoked.")
	ErrAssetInvalid  = apperr.Invalid("site_asset_invalid", "Site asset data is invalid.")
	ErrAssetNotFound = apperr.NotFound("site_asset_not_found", "Site asset not found.")
	ErrAssetExists   = apperr.Conflict("site_asset_exists", "A site asset with this local code already exists in the tent.")
)

// Package scansite adapts media QR peek into QMS public-report place resolution.
package scansite

import (
	"context"
	"strings"

	mediadomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// LabelPeeker looks up a QR label by opaque scan token (no tenant header).
type LabelPeeker interface {
	PeekByToken(ctx context.Context, token string) (*mediadomain.QRLabel, error)
}

// Bridge maps QR labels to QMS ScannedSite values.
type Bridge struct{ Labels LabelPeeker }

// Peek resolves a scan token for anonymous reporting.
func (b Bridge) Peek(ctx context.Context, token string) (*app.ScannedSite, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, mediadomain.ErrQRNotFound
	}
	label, err := b.Labels.PeekByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	mode := mediadomain.AccessStatus(label)
	return &app.ScannedSite{
		TenantID:   label.TenantID,
		LabelID:    label.ID,
		Path: scope.Path{
			SectorID: label.SectorID, RegionID: label.RegionID,
			CampID: label.CampID, TentID: label.TentID,
		},
		PlaceCode:  label.PlaceCode,
		AssetID:    label.AssetID,
		Active:     label.Active() && mode != mediadomain.AccessRevoked,
		Reportable: mediadomain.AllowsPublicReport(label),
		AccessMode: mode,
		StrictCode: label.StrictCode,
	}, nil
}

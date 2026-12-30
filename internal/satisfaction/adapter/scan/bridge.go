// Package scan lets the ratings use the stickers and scan sessions of the
// quality module, so that both are protected in the same way.
package scan

import (
	"context"
	"strings"

	"github.com/google/uuid"

	qmsapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	qms "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/app"
)

type sessions interface {
	PeekReportSession(ctx context.Context, sessionToken, qrToken string) (*qmsapp.ReportSession, error)
}

// Bridge implements app.Scan.
type Bridge struct {
	Sites    qmsapp.ScanSite
	Sessions sessions
}

func (b Bridge) Site(ctx context.Context, token string) (app.Site, error) {
	site, err := b.Sites.Peek(ctx, token)
	if err != nil {
		return app.Site{}, err
	}
	if site == nil || !site.Active {
		return app.Site{}, qms.ErrQRRevoked
	}
	return app.Site{TenantID: site.TenantID, Path: site.Path}, nil
}

func (b Bridge) Session(ctx context.Context, sessionToken, token string) (uuid.UUID, error) {
	if strings.TrimSpace(sessionToken) == "" {
		return uuid.Nil, qms.ErrSessionRequired
	}
	s, err := b.Sessions.PeekReportSession(ctx, sessionToken, token)
	if err != nil {
		return uuid.Nil, err
	}
	return s.ID, nil
}

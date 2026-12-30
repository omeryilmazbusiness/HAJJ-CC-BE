package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/kv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pow"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/sessionkv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

type recordingBot struct {
	*pow.Keeper
	extra []int
}

func (r *recordingBot) Challenge(subject string, extra int) (string, error) {
	r.extra = append(r.extra, extra)
	return r.Keeper.Challenge(subject, extra)
}

func TestSessionCostsAProof(t *testing.T) {
	ctx, bots := context.Background(), &recordingBot{Keeper: pow.New("secret", time.Now)}
	svc := app.NewIssues(&memTx{}, &memIssues{}, nil, nil, nil, nil, nil, time.Now).EnableHardenedPublic(
		&fixedScan{site: &app.ScannedSite{TenantID: uuid.New(), LabelID: uuid.New(), Active: true, Reportable: true, AccessMode: "active"}},
		sessionkv.Bridge{Store: kv.NewMemory(time.Now)}, bots, nil, nil, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})

	challenge, err := svc.ReportChallenge(ctx, "tok", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	proof := pow.Solve(challenge)
	for _, tc := range []struct {
		name, qr, proof string
		want            error
	}{
		{"none", "tok", "", domain.ErrProofFailed},
		{"unsolved", "tok", challenge, domain.ErrProofFailed},
		{"for another label", "tok2", proof, domain.ErrProofFailed},
		{"solved", "tok", proof, nil},
		{"again", "tok", proof, domain.ErrProofFailed},
	} {
		if _, err := svc.OpenReportSession(ctx, tc.qr, tc.proof, "", "192.0.2.1"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}

	// The first ten of a minute are cheap, then the work doubles with each doubling.
	for range 40 {
		if _, err := svc.ReportChallenge(ctx, "tok", "192.0.2.1"); err != nil {
			t.Fatal(err)
		}
	}
	if e := bots.extra; e[9] != 0 || e[10] != 1 || e[19] != 1 || e[20] != 2 || e[40] != 3 {
		t.Errorf("extra doublings = %v", e)
	}
	// Another label at the same address is not slowed down yet.
	if _, err := svc.ReportChallenge(ctx, "tok2", "192.0.2.1"); err != nil || bots.extra[41] != 0 {
		t.Errorf("another label: %v, %v", bots.extra[41], err)
	}
}

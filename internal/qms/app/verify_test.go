package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type fakeClock struct{ t time.Time }

func newFakeClock() *fakeClock               { return &fakeClock{t: time.Now().UTC()} }
func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

type fakePromoter struct {
	errs      map[string]error // per tempKey error
	promoted  []string
	discarded []string
	seq       int
}

func (p *fakePromoter) Promote(_ context.Context, tenantID uuid.UUID, tempKey string) (string, error) {
	if err := p.errs[tempKey]; err != nil {
		return "", err
	}
	p.seq++
	perm := fmt.Sprintf("tenants/%s/media/photos/2026/12/p%d.jpg", tenantID, p.seq)
	p.promoted = append(p.promoted, perm)
	return perm, nil
}

func (p *fakePromoter) Discard(_ context.Context, _ uuid.UUID, objectKey string) error {
	p.discarded = append(p.discarded, objectKey)
	return nil
}

type fakeRewriter struct {
	replaced map[uuid.UUID]string
	err      error
}

func (r *fakeRewriter) ReplaceObjectKey(_ context.Context, attachmentID uuid.UUID, objectKey, _ string) error {
	if r.err != nil {
		return r.err
	}
	if r.replaced == nil {
		r.replaced = map[uuid.UUID]string{}
	}
	r.replaced[attachmentID] = objectKey
	return nil
}

func seedPendingIssue(t *testing.T, store *memIssues, tenant uuid.UUID, tempKeys ...string) *domain.Issue {
	t.Helper()
	var photos []domain.Attachment
	for _, k := range tempKeys {
		photos = append(photos, domain.Attachment{
			ID: uuid.New(), TenantID: tenant, ObjectKey: k, ContentType: "image/jpeg", CreatedAt: time.Now().UTC(),
		})
	}
	iss, err := domain.CreatePublicIssue(
		uuid.New(), tenant, uuid.New(), domain.PublicReport{Description: "water dripping from AC", Media: photos},
		scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()},
		"ARF-IRQ-C01-T001", uuid.Nil, nil, time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("CreatePublicIssue: %v", err)
	}
	if err := store.Insert(context.Background(), iss); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	return iss
}

func TestVerifyPendingPromotesOpensAndDiscardsTemp(t *testing.T) {
	tenant := uuid.New()
	store := &memIssues{byID: map[uuid.UUID]*domain.Issue{}}
	outbox := &memOutbox{}
	clock := newFakeClock()
	svc := app.NewIssues(&memTx{}, store, nil, nil, nil, outbox, nil, clock.Now)

	tempKey := "tenants/" + tenant.String() + "/media/temp/s1/a.jpg"
	iss := seedPendingIssue(t, store, tenant, tempKey)

	promoter := &fakePromoter{}
	rewriter := &fakeRewriter{}
	out, err := svc.VerifyPending(context.Background(), tenant, iss.ID, promoter, rewriter)
	if err != nil {
		t.Fatalf("VerifyPending: %v", err)
	}
	if out.Status != domain.StatusOpen || out.Classification != domain.ClassManual {
		t.Fatalf("unexpected state: status=%q classification=%q", out.Status, out.Classification)
	}
	if outbox.n != 1 {
		t.Fatalf("outbox events = %d, want 1", outbox.n)
	}
	if len(rewriter.replaced) != 1 || !slices.Contains(promoter.discarded, tempKey) {
		t.Fatalf("rewriter=%v discarded=%v", rewriter.replaced, promoter.discarded)
	}
}

func TestVerifyPendingTransientErrorRetriesAndCleansPartialPromotion(t *testing.T) {
	tenant := uuid.New()
	store := &memIssues{byID: map[uuid.UUID]*domain.Issue{}}
	outbox := &memOutbox{}
	clock := newFakeClock()
	svc := app.NewIssues(&memTx{}, store, nil, nil, nil, outbox, nil, clock.Now)

	t1 := "tenants/" + tenant.String() + "/media/temp/s1/a.jpg"
	t2 := "tenants/" + tenant.String() + "/media/temp/s1/b.jpg"
	iss := seedPendingIssue(t, store, tenant, t1, t2)

	// First photo promotes; second hits a transient S3 503.
	promoter := &fakePromoter{errs: map[string]error{t2: errors.New("s3 503 temporary")}}
	out, err := svc.VerifyPending(context.Background(), tenant, iss.ID, promoter, &fakeRewriter{})
	if err != nil {
		t.Fatalf("VerifyPending: %v", err)
	}
	if out.Status != domain.StatusPendingVerification || out.VerifyAttempts != 1 || out.VerifyNextAt == nil {
		t.Fatalf("expected retry scheduled: %+v", out)
	}
	if outbox.n != 0 {
		t.Fatalf("outbox must stay empty on retry, got %d", outbox.n)
	}
	// The first promoted permanent key must be discarded so no orphan remains,
	// while quarantine keys stay intact for the next retry.
	if len(promoter.promoted) != 1 || !slices.Contains(promoter.discarded, promoter.promoted[0]) {
		t.Fatalf("partial permanent key not cleaned: promoted=%v discarded=%v", promoter.promoted, promoter.discarded)
	}
	if slices.Contains(promoter.discarded, t1) || slices.Contains(promoter.discarded, t2) {
		t.Fatalf("quarantine keys must not be discarded on transient retry: %v", promoter.discarded)
	}

	// Before backoff elapses, VerifyPending is a no-op.
	promoter.errs = nil
	if _, err := svc.VerifyPending(context.Background(), tenant, iss.ID, promoter, &fakeRewriter{}); err != nil {
		t.Fatal(err)
	}
	if store.byID[iss.ID].Status != domain.StatusPendingVerification {
		t.Fatal("must not retry before VerifyNextAt")
	}

	// Once backoff elapses, the retry succeeds.
	clock.Advance(time.Minute)
	out, err = svc.VerifyPending(context.Background(), tenant, iss.ID, promoter, &fakeRewriter{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != domain.StatusOpen {
		t.Fatalf("status = %q, want open after retry", out.Status)
	}
}

func TestVerifyPendingPermanentRejectionDiscardsTempAndPromoted(t *testing.T) {
	tenant := uuid.New()
	store := &memIssues{byID: map[uuid.UUID]*domain.Issue{}}
	clock := newFakeClock()
	svc := app.NewIssues(&memTx{}, store, nil, nil, nil, &memOutbox{}, nil, clock.Now)

	t1 := "tenants/" + tenant.String() + "/media/temp/s1/ok.jpg"
	t2 := "tenants/" + tenant.String() + "/media/temp/s1/bad.bin"
	iss := seedPendingIssue(t, store, tenant, t1, t2)

	promoter := &fakePromoter{errs: map[string]error{t2: fmt.Errorf("%w: not an image", domain.ErrMediaRejected)}}
	out, err := svc.VerifyPending(context.Background(), tenant, iss.ID, promoter, &fakeRewriter{})
	if err != nil {
		t.Fatalf("VerifyPending: %v", err)
	}
	if out.Status != domain.StatusRejected {
		t.Fatalf("status = %q, want rejected", out.Status)
	}
	for _, k := range []string{promoter.promoted[0], t1, t2} {
		if !slices.Contains(promoter.discarded, k) {
			t.Errorf("expected %q to be discarded on rejection, got %v", k, promoter.discarded)
		}
	}
}

package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

func TestEvidenceKeyLayout(t *testing.T) {
	tenant := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	task := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	unit := uuid.MustParse("33333333-3333-3333-3333-333333333333")
	ev := uuid.MustParse("44444444-4444-4444-4444-444444444444")

	key := domain.EvidenceKey(tenant, task, unit, ev, "image/jpeg")
	want := "tenants/11111111-1111-1111-1111-111111111111/work/evidence/22222222-2222-2222-2222-222222222222/33333333-3333-3333-3333-333333333333/44444444-4444-4444-4444-444444444444.jpg"
	if key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
	if !domain.BelongsToTenant(key, tenant) {
		t.Fatal("key should belong to tenant")
	}
	if domain.BelongsToTenant(key, uuid.New()) {
		t.Fatal("key must not belong to another tenant")
	}
	gotTask, gotUnit, gotEv, ok := domain.ParseEvidenceKey(key, tenant)
	if !ok || gotTask != task || gotUnit != unit || gotEv != ev {
		t.Fatalf("ParseEvidenceKey = %v %v %v %v", gotTask, gotUnit, gotEv, ok)
	}
}

func TestDatedKeys(t *testing.T) {
	tenant := uuid.MustParse("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	id := uuid.MustParse("bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb")
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	photo := domain.PhotoKey(tenant, id, "image/png", at)
	if !strings.Contains(photo, "/media/photos/2026/12/") || !strings.HasSuffix(photo, ".png") {
		t.Fatalf("photo key unexpected: %s", photo)
	}
	doc := domain.DocumentKey(tenant, id, "application/pdf", at)
	if !strings.Contains(doc, "/media/documents/2026/12/") || !strings.HasSuffix(doc, ".pdf") {
		t.Fatalf("document key unexpected: %s", doc)
	}
	qr := domain.QRLabelKey(tenant, id)
	if !strings.HasSuffix(qr, "/qr/labels/"+id.String()+".png") {
		t.Fatalf("qr key unexpected: %s", qr)
	}
	exp := domain.ExportKey(tenant, id, "report.csv", at)
	if !strings.HasSuffix(exp, "/exports/2026/12/"+id.String()+"/report.csv") {
		t.Fatalf("export key unexpected: %s", exp)
	}
}

func TestContentTypeGate(t *testing.T) {
	if !domain.ContentTypeAllowed(domain.PurposeWorkEvidence, "image/jpeg") {
		t.Fatal("jpeg should be allowed for evidence")
	}
	if domain.ContentTypeAllowed(domain.PurposeWorkEvidence, "application/pdf") {
		t.Fatal("pdf is not a field photo")
	}
	if !domain.ContentTypeAllowed(domain.PurposeDocument, "application/pdf") {
		t.Fatal("pdf should be allowed for documents")
	}
	if domain.NormalizeContentType("Image/JPEG; charset=binary") != "image/jpeg" {
		t.Fatal("normalize failed")
	}
}

package objectstore_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
)

func TestTheSizeIsPartOfTheSignature(t *testing.T) {
	s, err := objectstore.NewS3(objectstore.Config{Endpoint: "https://bucket.example", Bucket: "b", AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	for size, want := range map[int64]bool{0: false, 1234: true} {
		put, err := s.PresignPutURL(context.Background(), "a.jpg", "image/jpeg", size, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(put.URL)
		if signed := u.Query().Get("X-Amz-SignedHeaders"); strings.Contains(signed, "content-length") != want {
			t.Errorf("size %d signs %q", size, signed)
		}
	}
}

// Command seedbucket writes the documented key-prefix markers into the
// configured private media bucket so the Railway file browser shows the tree.
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
)

func main() {
	cfg := objectstore.Config{
		Endpoint:        first(os.Getenv("OBJECT_STORE_ENDPOINT"), os.Getenv("AWS_ENDPOINT_URL")),
		Region:          first(os.Getenv("OBJECT_STORE_REGION"), os.Getenv("AWS_DEFAULT_REGION"), "auto"),
		Bucket:          first(os.Getenv("OBJECT_STORE_BUCKET"), os.Getenv("AWS_S3_BUCKET_NAME")),
		AccessKeyID:     first(os.Getenv("OBJECT_STORE_ACCESS_KEY_ID"), os.Getenv("AWS_ACCESS_KEY_ID")),
		SecretAccessKey: first(os.Getenv("OBJECT_STORE_SECRET_ACCESS_KEY"), os.Getenv("AWS_SECRET_ACCESS_KEY")),
		PathStyle:       strings.EqualFold(first(os.Getenv("OBJECT_STORE_URL_STYLE"), os.Getenv("AWS_S3_URL_STYLE")), "path"),
	}
	store, err := objectstore.NewS3(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "seedbucket:", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	for _, key := range domain.LayoutMarkerKeys() {
		body := []byte{}
		ct := "application/octet-stream"
		if key == "_readme.txt" {
			body = []byte(domain.LayoutReadme)
			ct = "text/plain; charset=utf-8"
		}
		if err := store.Put(ctx, objectstore.PutRequest{
			Key: key, ContentType: ct, Body: bytes.NewReader(body), Size: int64(len(body)),
		}); err != nil {
			fmt.Fprintln(os.Stderr, "seedbucket:", key, err)
			os.Exit(1)
		}
		fmt.Println("wrote", key)
	}
	fmt.Println("bucket layout ready:", cfg.Bucket)
}

func first(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

package objectstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3 is an S3-compatible Store (Railway Buckets, MinIO, AWS).
type S3 struct {
	client    *s3.Client
	presigner *s3.PresignClient
	bucket    string
}

// NewS3 builds a client pointed at cfg.Endpoint. Credentials are static:
// Railway injects them; we never fall through to the host's AWS profile.
func NewS3(cfg Config) (*S3, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	region := cfg.Region
	if region == "" {
		region = "auto"
	}
	awsCfg := aws.Config{
		Region: region,
		Credentials: credentials.NewStaticCredentialsProvider(
			cfg.AccessKeyID, cfg.SecretAccessKey, "",
		),
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = cfg.PathStyle
	})
	return &S3{client: client, presigner: s3.NewPresignClient(client), bucket: cfg.Bucket}, nil
}

func (s *S3) PresignPutURL(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (PresignPut, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}
	headers := map[string]string{}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
		headers["Content-Type"] = contentType
	}
	if size > 0 {
		// Part of the signature. Browsers send the header by themselves.
		in.ContentLength = aws.Int64(size)
	}
	out, err := s.presigner.PresignPutObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return PresignPut{}, fmt.Errorf("presign put: %w", err)
	}
	return PresignPut{
		URL:       out.URL,
		Headers:   headers,
		ExpiresAt: time.Now().UTC().Add(ttl),
	}, nil
}

func (s *S3) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (PresignGet, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	out, err := s.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return PresignGet{}, fmt.Errorf("presign get: %w", err)
	}
	return PresignGet{URL: out.URL, ExpiresAt: time.Now().UTC().Add(ttl)}, nil
}

func (s *S3) Head(ctx context.Context, key string) (bool, string, int64, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isNotFound(err) {
			return false, "", 0, nil
		}
		return false, "", 0, fmt.Errorf("head object: %w", err)
	}
	ct := ""
	if out.ContentType != nil {
		ct = *out.ContentType
	}
	var size int64
	if out.ContentLength != nil {
		size = *out.ContentLength
	}
	return true, ct, size, nil
}

func (s *S3) Put(ctx context.Context, req PutRequest) error {
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(req.Key),
		Body:   req.Body,
	}
	if req.ContentType != "" {
		in.ContentType = aws.String(req.ContentType)
	}
	if req.Size > 0 {
		in.ContentLength = aws.Int64(req.Size)
	}
	if _, err := s.client.PutObject(ctx, in); err != nil {
		return fmt.Errorf("put object: %w", err)
	}
	return nil
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isNotFound(err) {
			return nil, "", 0, fmt.Errorf("get object: not found")
		}
		return nil, "", 0, fmt.Errorf("get object: %w", err)
	}
	ct := ""
	if out.ContentType != nil {
		ct = *out.ContentType
	}
	var size int64
	if out.ContentLength != nil {
		size = *out.ContentLength
	}
	return out.Body, ct, size, nil
}

// Copy duplicates an object inside the bucket.
func (s *S3) Copy(ctx context.Context, from, to string) error {
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     aws.String(s.bucket),
		Key:        aws.String(to),
		CopySource: aws.String(s.bucket + "/" + from), // keys are made of letters, digits and dashes
	})
	if err != nil {
		return fmt.Errorf("copy object: %w", err)
	}
	return nil
}

// AllowOrigins lets pages of these origins upload to and read from the bucket
// with the presigned addresses that the API hands out.
func (s *S3) AllowOrigins(ctx context.Context, origins []string) error {
	_, err := s.client.PutBucketCors(ctx, &s3.PutBucketCorsInput{
		Bucket: aws.String(s.bucket),
		CORSConfiguration: &types.CORSConfiguration{CORSRules: []types.CORSRule{{
			AllowedOrigins: origins,
			AllowedMethods: []string{"GET", "PUT"},
			AllowedHeaders: []string{"content-type"},
			MaxAgeSeconds:  aws.Int32(3600),
		}}},
	})
	if err != nil {
		return fmt.Errorf("bucket cors: %w", err)
	}
	return nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("delete object: %w", err)
	}
	return nil
}

// Sweep is what DeleteOlderThan did and what it left.
type Sweep struct {
	Deleted   int
	Kept      int
	KeptBytes int64
}

// sweepers is how many objects are deleted at the same time.
const sweepers = 16

// DeleteOlderThan removes the objects under prefix whose LastModified timestamp
// is before cutoff, up to limit of them. Used by the worker to reclaim expired
// quarantine uploads without requiring per-tenant S3 lifecycle rules.
func (s *S3) DeleteOlderThan(ctx context.Context, prefix string, cutoff time.Time, limit int) (Sweep, error) {
	var (
		out   Sweep
		pages = s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(prefix)})
	)
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return out, fmt.Errorf("list objects %q: %w", prefix, err)
		}
		var old []string
		for _, obj := range page.Contents {
			if obj.Key == nil {
				continue
			}
			if obj.LastModified == nil || !obj.LastModified.Before(cutoff) || out.Deleted+len(old) >= limit {
				out.Kept++
				out.KeptBytes += aws.ToInt64(obj.Size)
				continue
			}
			old = append(old, *obj.Key)
		}
		n, err := s.deleteAll(ctx, old)
		out.Deleted += n
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// deleteAll returns how many it deleted, and the first error.
func (s *S3) deleteAll(ctx context.Context, keys []string) (int, error) {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done int
		fail error
		next = make(chan string)
	)
	for range min(sweepers, len(keys)) {
		wg.Go(func() {
			for key := range next {
				err := s.Delete(ctx, key)
				mu.Lock()
				if err == nil {
					done++
				} else if fail == nil {
					fail = err
				}
				mu.Unlock()
			}
		})
	}
	for _, key := range keys {
		next <- key
	}
	close(next)
	wg.Wait()
	return done, fail
}

func isNotFound(err error) bool {
	var nsk *types.NotFound
	var api smithy.APIError
	if errors.As(err, &nsk) {
		return true
	}
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "NotFound", "NoSuchKey", "404":
			return true
		}
	}
	return false
}

package storage

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithy "github.com/aws/smithy-go"
)

type R2Config struct {
	Endpoint        string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
}

type R2Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

func NewR2Store(cfg R2Config) (*R2Store, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, errors.New("storage: incomplete R2 configuration")
	}

	awsCfg := aws.Config{
		Region:      "auto",
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = true
	})

	return &R2Store{
		client:  client,
		presign: s3.NewPresignClient(client),
		bucket:  cfg.Bucket,
	}, nil
}

func (s *R2Store) PresignPut(ctx context.Context, key, contentType string, size int64, expiresAt time.Time) (PresignedUpload, error) {
	ttl := time.Until(expiresAt).Truncate(time.Second)
	if ttl <= 0 || !strings.HasPrefix(key, StagingPrefix) || size <= 0 || contentType == "" {
		return PresignedUpload{}, errors.New("invalid staging grant")
	}
	in := &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(size),
		IfNoneMatch:   aws.String("*"),
	}
	req, err := s.presign.PresignPutObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return PresignedUpload{}, fmt.Errorf("presign put: %w", err)
	}

	u, err := url.Parse(req.URL)
	if err != nil {
		return PresignedUpload{}, errors.New("invalid signed upload URL")
	}
	signedAt, err := time.Parse("20060102T150405Z", u.Query().Get("X-Amz-Date"))
	if err != nil || u.Query().Get("X-Amz-Expires") != strconv.FormatInt(int64(ttl/time.Second), 10) || signedAt.Add(ttl).After(expiresAt) {
		return PresignedUpload{}, errors.New("invalid signed upload deadline")
	}
	signed := ";" + u.Query().Get("X-Amz-SignedHeaders") + ";"
	headers := map[string]string{
		"Content-Length": strconv.FormatInt(size, 10),
		"Content-Type":   contentType,
		"If-None-Match":  "*",
	}
	for name, value := range headers {
		if req.SignedHeader.Get(name) != value || !strings.Contains(signed, ";"+strings.ToLower(name)+";") {
			return PresignedUpload{}, fmt.Errorf("missing signed upload constraint: %s", name)
		}
	}
	return PresignedUpload{URL: req.URL, Method: req.Method, Headers: headers}, nil
}

func (s *R2Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign get: %w", err)
	}
	return req.URL, nil
}

func (s *R2Store) Head(ctx context.Context, key string) (HeadResult, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		var notFound *types.NotFound
		if errors.As(err, &notFound) {
			return HeadResult{}, fmt.Errorf("head object %q: %w", key, ErrNotFound)
		}

		var apiErr smithy.APIError
		if errors.As(err, &apiErr) {
			code := apiErr.ErrorCode()
			if code == "NotFound" || code == "NoSuchKey" {
				return HeadResult{}, fmt.Errorf("head object %q: %w", key, ErrNotFound)
			}
		}
		return HeadResult{}, fmt.Errorf("head object: %w", err)
	}
	res := HeadResult{ETag: aws.ToString(out.ETag)}
	if out.ContentLength != nil {
		res.SizeBytes = *out.ContentLength
	}
	if out.ContentType != nil {
		res.ContentType = *out.ContentType
	}
	return res, nil
}

func (s *R2Store) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return cleanupError(err)
	}
	return nil
}

func (s *R2Store) Copy(ctx context.Context, source, destination, etag string) error {
	if etag == "" {
		return ErrSourceChanged
	}
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:            aws.String(s.bucket),
		Key:               aws.String(destination),
		CopySource:        aws.String(s.bucket + "/" + source),
		CopySourceIfMatch: aws.String(etag),
	})
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "PreconditionFailed" {
		return ErrSourceChanged
	}
	return err
}

// Log the provider code without the SDK's request URL or object name.
func ErrorCode(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	if errors.Is(err, ErrNotFound) {
		return "NotFound"
	}
	if errors.Is(err, ErrSourceChanged) {
		return "SourceChanged"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Timeout"
	}
	return fmt.Sprintf("%T", err)
}

func cleanupError(err error) error {
	var api smithy.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "AccessDenied", "Forbidden", "InvalidAccessKeyId", "SignatureDoesNotMatch":
			return ErrPermission
		case "NoSuchKey":
			return ErrNotFound
		}
	}
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(err, &httpErr) && (httpErr.HTTPStatusCode() == 403 || httpErr.HTTPStatusCode() == 401) {
		return ErrPermission
	}
	return err
}

func (s *R2Store) List(ctx context.Context, prefix, cursor string) (InventoryPage, error) {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(prefix), MaxKeys: aws.Int32(1000)}
	if cursor != "" {
		in.ContinuationToken = aws.String(cursor)
	}
	out, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return InventoryPage{}, cleanupError(err)
	}
	page := InventoryPage{Next: aws.ToString(out.NextContinuationToken)}
	if out.IsTruncated == nil || *out.IsTruncated != (page.Next != "") || (cursor != "" && page.Next == cursor) || (out.KeyCount != nil && int(*out.KeyCount) != len(out.Contents)) {
		return InventoryPage{}, ErrIncomplete
	}
	for _, o := range out.Contents {
		if o.Key == nil || *o.Key == "" || !strings.HasPrefix(*o.Key, prefix) || o.Size == nil || *o.Size < 0 {
			return InventoryPage{}, ErrIncomplete
		}
		page.Objects = append(page.Objects, InventoryObject{Key: *o.Key, Size: *o.Size})
	}
	return page, nil
}

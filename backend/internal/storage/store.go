// Package storage abstracts the object store used to hold user-uploaded files
// (currently set videos in Cloudflare R2). The ObjectStore interface keeps the
// videos service decoupled from the concrete S3/R2 client so it can be faked in
// tests, and so a different backend (R2, S3, GCS) could be swapped in later.
package storage

import (
	"context"
	"errors"
	"time"
)

const (
	StagingPrefix     = "staging/"
	PermanentPrefix   = "videos/"
	LegacyUserPrefix  = "users/"
	LegacyVideoFolder = "set-videos"
)

var ErrNotFound = errors.New("storage: object not found")

type PresignedUpload struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
}

var ErrSourceChanged = errors.New("storage: upload changed")

type HeadResult struct {
	ETag        string
	SizeBytes   int64
	ContentType string
}

type ObjectStore interface {
	PresignPut(ctx context.Context, key, contentType string, size int64, expiresAt time.Time) (PresignedUpload, error)
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	Head(ctx context.Context, key string) (HeadResult, error)
	Copy(ctx context.Context, source, destination, etag string) error
	Delete(ctx context.Context, key string) error
}

type InventoryObject struct {
	Key  string
	Size int64
}

type InventoryPage struct {
	Objects []InventoryObject
	Next    string
}

type CleanupStore interface {
	List(ctx context.Context, prefix, cursor string) (InventoryPage, error)
	Delete(ctx context.Context, key string) error
}

var ErrPermission = errors.New("storage: permission denied")
var ErrIncomplete = errors.New("storage: incomplete inventory")

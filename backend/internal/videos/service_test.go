package videos

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

func silentLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func testLimits() Limits {
	return Limits{UploadsEnabled: true, MaxBytes: 100 * 1024 * 1024, MaxPerUser: 5, MaxPerDay: 10}
}

// ─── fakes ──────────────────────────────────────────────────────────────────

type fakeRepo struct {
	Repository
	reserveFn    func(*generated.VideoUploadAttempt) (*generated.VideoUploadAttempt, error)
	updateNoteFn func(ctx context.Context, videoID, ownerID uuid.UUID, note *string) (*generated.SetVideo, error)
	softDeleteFn func(ctx context.Context, videoID, ownerID uuid.UUID) (string, error)
	listFn       func(ctx context.Context, sessionID, ownerID uuid.UUID) ([]generated.SetVideo, error)

	sessionOwnerFn func(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error)
	videoOwnerFn   func(ctx context.Context, videoID uuid.UUID) (uuid.UUID, error)
	markReviewedFn func(ctx context.Context, videoID, reviewerID uuid.UUID) (*generated.SetVideo, error)
}

func (f *fakeRepo) GetSessionOwner(ctx context.Context, s uuid.UUID) (uuid.UUID, error) {
	if f.sessionOwnerFn == nil {
		return uuid.Nil, nil
	}
	return f.sessionOwnerFn(ctx, s)
}

func (f *fakeRepo) GetVideoOwner(ctx context.Context, v uuid.UUID) (uuid.UUID, error) {
	if f.videoOwnerFn == nil {
		return uuid.Nil, nil
	}
	return f.videoOwnerFn(ctx, v)
}

func (f *fakeRepo) MarkReviewed(ctx context.Context, v, r uuid.UUID) (*generated.SetVideo, error) {
	if f.markReviewedFn == nil {
		return nil, nil
	}
	return f.markReviewedFn(ctx, v, r)
}

func (f *fakeRepo) Reserve(_ context.Context, a *generated.VideoUploadAttempt, _ Limits, _ *uuid.UUID) (*generated.VideoUploadAttempt, error) {
	return f.reserveFn(a)
}
func (f *fakeRepo) Deleted(context.Context, string) error { return nil }
func (f *fakeRepo) UpdateNote(ctx context.Context, v, o uuid.UUID, n *string) (*generated.SetVideo, error) {
	return f.updateNoteFn(ctx, v, o, n)
}
func (f *fakeRepo) SoftDelete(ctx context.Context, v, o uuid.UUID) (string, error) {
	return f.softDeleteFn(ctx, v, o)
}
func (f *fakeRepo) ListBySession(ctx context.Context, s, o uuid.UUID) ([]generated.SetVideo, error) {
	return f.listFn(ctx, s, o)
}

type fakeStore struct {
	copyFn       func(source, key, etag string) error
	presignPutFn func(ctx context.Context, key, ct string, size int64, expiresAt time.Time) (storage.PresignedUpload, error)
	presignGetFn func(ctx context.Context, key string, ttl time.Duration) (string, error)
	headFn       func(ctx context.Context, key string) (storage.HeadResult, error)
	deleted      []string
	deleteErr    error
}

func (f *fakeStore) PresignPut(ctx context.Context, key, ct string, size int64, expiresAt time.Time) (storage.PresignedUpload, error) {
	if f.presignPutFn != nil {
		return f.presignPutFn(ctx, key, ct, size, expiresAt)
	}
	return storage.PresignedUpload{URL: "https://r2/" + key, Method: "PUT"}, nil
}
func (f *fakeStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if f.presignGetFn != nil {
		return f.presignGetFn(ctx, key, ttl)
	}
	return "https://r2/get/" + key, nil
}
func (f *fakeStore) Head(ctx context.Context, key string) (storage.HeadResult, error) {
	return f.headFn(ctx, key)
}
func (f *fakeStore) Delete(ctx context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return f.deleteErr
}

func (f *fakeStore) Copy(_ context.Context, source, key, etag string) error {
	return f.copyFn(source, key, etag)
}

// ─── CreateUpload ───────────────────────────────────────────────────────────

func repeatRune(r rune, n int) string {
	out := make([]rune, n)
	for i := range out {
		out[i] = r
	}
	return string(out)
}

func TestCreateUpload_RejectsInvalidMetadata(t *testing.T) {
	cases := []struct {
		name string
		in   CreateVideoUploadRequest
	}{
		{
			name: "empty filename",
			in:   CreateVideoUploadRequest{Filename: "  ", ContentType: "video/mp4", SizeBytes: 10},
		},
		{
			name: "overlong filename",
			in:   CreateVideoUploadRequest{Filename: repeatRune('a', maxFilenameChars+1), ContentType: "video/mp4", SizeBytes: 10},
		},
		{
			name: "negative duration",
			in:   CreateVideoUploadRequest{Filename: "x.mp4", ContentType: "video/mp4", SizeBytes: 10, DurationSec: ptr(-0.1)},
		},
		{
			name: "overlong note",
			in:   CreateVideoUploadRequest{Filename: "x.mp4", ContentType: "video/mp4", SizeBytes: 10, Note: ptr(repeatRune('n', maxVideoNoteChars+1))},
		},
		{
			name: "unsupported content type",
			in:   CreateVideoUploadRequest{Filename: "x.gif", ContentType: "image/gif", SizeBytes: 10},
		},
		{
			name: "oversize",
			in:   CreateVideoUploadRequest{Filename: "x.mp4", ContentType: "video/mp4", SizeBytes: testLimits().MaxBytes + 1},
		},
		{
			name: "empty file",
			in:   CreateVideoUploadRequest{Filename: "x.mp4", ContentType: "video/mp4", SizeBytes: 0},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewService(&fakeRepo{}, &fakeStore{}, testLimits(), silentLogger())
			_, err := svc.CreateUpload(context.Background(), uuid.New(), uuid.New(), uuid.New(), tc.in)
			if !errors.Is(err, apierr.ErrInvalidInput) {
				t.Fatalf("want ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestCreateUpload_AcceptsMetadataBoundaries(t *testing.T) {
	note := repeatRune('n', maxVideoNoteChars)
	var inserted *generated.VideoUploadAttempt
	repo := &fakeRepo{reserveFn: func(a *generated.VideoUploadAttempt) (*generated.VideoUploadAttempt, error) {
		inserted = a
		a.GrantExpiresAt = time.Now().Add(uploadURLTTL)
		return a, nil
	}}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	_, err := svc.CreateUpload(context.Background(), uuid.New(), uuid.New(), uuid.New(),
		CreateVideoUploadRequest{
			Filename:    repeatRune('f', maxFilenameChars),
			ContentType: "video/mp4",
			SizeBytes:   testLimits().MaxBytes,
			DurationSec: ptr(0.0),
			Note:        &note,
		})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inserted == nil || inserted.Note == nil || *inserted.Note != note {
		t.Fatalf("expected boundary note to reach repository, row=%+v", inserted)
	}
}

func TestUploadPaused(t *testing.T) {
	svc := NewService(&fakeRepo{}, &fakeStore{}, Limits{}, silentLogger())
	_, err := svc.CreateUpload(t.Context(), uuid.New(), uuid.New(), uuid.New(), CreateVideoUploadRequest{Filename: "x.mp4", ContentType: "video/mp4", SizeBytes: 2})
	if !errors.Is(err, errPaused) {
		t.Fatal(err)
	}
}

func TestVerifyRequiresMatchingMetadata(t *testing.T) {
	a := &generated.VideoUploadAttempt{LeaseUntil: ptr(time.Now().Add(time.Minute)), ContentType: "video/mp4", SizeBytes: 5}
	for _, head := range []storage.HeadResult{
		{SizeBytes: 4, ContentType: a.ContentType, ETag: "etag"},
		{SizeBytes: 6, ContentType: a.ContentType, ETag: "etag"},
		{SizeBytes: 5, ContentType: "video/webm", ETag: "etag"},
		{SizeBytes: 5, ETag: "etag"},
		{SizeBytes: 5, ContentType: a.ContentType},
		{SizeBytes: 5, ContentType: a.ContentType, ETag: "  "},
	} {
		svc := service{store: &fakeStore{headFn: func(context.Context, string) (storage.HeadResult, error) { return head, nil }}}
		if _, err := svc.verifyAndCopy(t.Context(), a); !errors.Is(err, apierr.ErrInvalidInput) {
			t.Fatalf("%+v: %v", head, err)
		}
	}
}

func TestListForSession_PlaybackOnlyForReady(t *testing.T) {
	repo := &fakeRepo{listFn: func(context.Context, uuid.UUID, uuid.UUID) ([]generated.SetVideo, error) {
		return []generated.SetVideo{
			{ID: uuid.New(), Status: "ready", StorageKey: "a.mp4"},
			{ID: uuid.New(), Status: "pending", StorageKey: "b.mp4"},
		}, nil
	}}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	out, err := svc.ListForSession(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("want 2 videos, got %d", len(out))
	}
	if out[0].PlaybackURL == nil {
		t.Error("ready video should have a playback url")
	}
	if out[1].PlaybackURL != nil {
		t.Error("pending video should not have a playback url")
	}
}

func TestListForSession_UnownedSessionYieldsEmpty(t *testing.T) {
	repo := &fakeRepo{listFn: func(context.Context, uuid.UUID, uuid.UUID) ([]generated.SetVideo, error) {
		return nil, gorm.ErrRecordNotFound
	}}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	out, err := svc.ListForSession(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("want empty list, got %d", len(out))
	}
}

func TestDelete_PurgesObject(t *testing.T) {
	repo := &fakeRepo{softDeleteFn: func(context.Context, uuid.UUID, uuid.UUID) (string, error) {
		return "users/x/set-videos/y.mp4", nil
	}}
	store := &fakeStore{}
	svc := NewService(repo, store, testLimits(), silentLogger())

	if err := svc.Delete(context.Background(), uuid.New(), uuid.New()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "users/x/set-videos/y.mp4" {
		t.Fatalf("expected object purge, deleted=%v", store.deleted)
	}
}

func TestDelete_NotFound(t *testing.T) {
	repo := &fakeRepo{softDeleteFn: func(context.Context, uuid.UUID, uuid.UUID) (string, error) {
		return "", gorm.ErrRecordNotFound
	}}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	if err := svc.Delete(context.Background(), uuid.New(), uuid.New()); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestUpdateNote_RejectsOverlongNote(t *testing.T) {
	repo := &fakeRepo{
		updateNoteFn: func(context.Context, uuid.UUID, uuid.UUID, *string) (*generated.SetVideo, error) {
			t.Fatal("repository should not be called for invalid note")
			return nil, nil
		},
	}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	_, err := svc.UpdateNote(context.Background(), uuid.New(), uuid.New(),
		UpdateVideoRequest{Note: ptr(repeatRune('n', maxVideoNoteChars+1))})
	if !errors.Is(err, apierr.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
}

func TestUpdateNote_AcceptsBoundaryNote(t *testing.T) {
	note := repeatRune('n', maxVideoNoteChars)
	repo := &fakeRepo{
		updateNoteFn: func(_ context.Context, id, ownerID uuid.UUID, got *string) (*generated.SetVideo, error) {
			if got == nil || *got != note {
				t.Fatalf("note passed to repo: %v", got)
			}
			return &generated.SetVideo{ID: id, UserID: ownerID, Status: "ready", StorageKey: "k.mp4", Note: got}, nil
		},
	}
	svc := NewService(repo, &fakeStore{}, testLimits(), silentLogger())

	out, err := svc.UpdateNote(context.Background(), uuid.New(), uuid.New(), UpdateVideoRequest{Note: &note})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Note == nil || *out.Note != note {
		t.Fatalf("response note mismatch: %+v", out.Note)
	}
}

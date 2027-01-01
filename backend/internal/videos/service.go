package videos

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

const (
	uploadURLTTL      = 10 * time.Minute
	playbackURLTTL    = 6 * time.Hour
	maxFilenameChars  = 255
	maxVideoNoteChars = 2000
)

var allowedContentTypes = map[string]string{
	"video/mp4":       "mp4",
	"video/quicktime": "mov",
	"video/webm":      "webm",
}

type Limits struct {
	UploadsEnabled bool
	MaxBytes       int64
	MaxPerUser     int
	MaxPerDay      int
}

type Service interface {
	Cancel(ctx context.Context, id, owner uuid.UUID) error
	CreateUpload(ctx context.Context, sessionID, setLogID, ownerID uuid.UUID, in CreateVideoUploadRequest) (*CreateVideoUploadResponse, error)
	Finalize(ctx context.Context, videoID, ownerID uuid.UUID) (*VideoResponse, error)
	ListForSession(ctx context.Context, sessionID, ownerID uuid.UUID) ([]VideoResponse, error)
	MarkReviewed(ctx context.Context, videoID, reviewerID uuid.UUID) (*VideoResponse, error)
	UpdateNote(ctx context.Context, videoID, ownerID uuid.UUID, in UpdateVideoRequest) (*VideoResponse, error)
	Delete(ctx context.Context, videoID, ownerID uuid.UUID) error
}

type service struct {
	repo   Repository
	store  storage.ObjectStore
	limits Limits
	log    *slog.Logger
}

func NewService(repo Repository, store storage.ObjectStore, limits Limits, log *slog.Logger) Service {
	return &service{repo: repo, store: store, limits: limits, log: log}
}

func validateUploadMetadata(in CreateVideoUploadRequest) error {
	if strings.TrimSpace(in.Filename) == "" {
		return fmt.Errorf("%w: filename is required", apierr.ErrInvalidInput)
	}
	if len([]rune(in.Filename)) > maxFilenameChars {
		return fmt.Errorf("%w: filename exceeds %d characters", apierr.ErrInvalidInput, maxFilenameChars)
	}
	if in.DurationSec != nil && *in.DurationSec < 0 {
		return fmt.Errorf("%w: duration_sec must be non-negative", apierr.ErrInvalidInput)
	}
	return validateVideoNote(in.Note)
}

func validateVideoNote(note *string) error {
	if note != nil && len([]rune(*note)) > maxVideoNoteChars {
		return fmt.Errorf("%w: note exceeds %d characters", apierr.ErrInvalidInput, maxVideoNoteChars)
	}
	return nil
}

func (s *service) CreateUpload(ctx context.Context, sessionID, setLogID, ownerID uuid.UUID, in CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
	if err := validateUploadMetadata(in); err != nil {
		return nil, err
	}
	if !s.limits.UploadsEnabled {
		return nil, errPaused
	}
	_, ok := allowedContentTypes[in.ContentType]
	if !ok {
		return nil, fmt.Errorf("%w: unsupported content type %q", apierr.ErrInvalidInput, in.ContentType)
	}
	if in.SizeBytes <= 0 {
		return nil, fmt.Errorf("%w: size_bytes must be positive", apierr.ErrInvalidInput)
	}
	if in.SizeBytes > s.limits.MaxBytes {
		return nil, fmt.Errorf("%w: file exceeds the %d byte limit", apierr.ErrInvalidInput, s.limits.MaxBytes)
	}

	requestID := uuid.New()
	if in.RequestID != nil {
		requestID = *in.RequestID
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, apierr.ErrInvalidInput
	}
	id := uuid.New()
	a, err := s.repo.Reserve(ctx, &generated.VideoUploadAttempt{
		ID:           id,
		SessionID:    sessionID,
		SetLogID:     setLogID,
		UserID:       ownerID,
		RequestID:    requestID,
		Fingerprint:  fmt.Sprintf("%x", sha256.Sum256(data)),
		StagingKey:   fmt.Sprintf("staging/%s/%s", id, uuid.New()),
		ContentType:  in.ContentType,
		SizeBytes:    in.SizeBytes,
		OriginalName: &in.Filename,
		DurationSec:  in.DurationSec,
		Note:         in.Note,
	}, s.limits, in.ReplacePendingID)
	if err != nil {
		return nil, uploadError(err)
	}
	upload, err := s.store.PresignPut(ctx, a.StagingKey, a.ContentType, a.SizeBytes, a.GrantExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("presign upload: %w", err)
	}
	return &CreateVideoUploadResponse{
		Video:          mapVideo(*attemptVideo(a), nil),
		Upload:         upload,
		GrantExpiresAt: a.GrantExpiresAt,
		FinalizeBy:     a.FinalizeBy,
	}, nil
}

func uploadError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apierr.ErrNotFound
	}
	return err
}

func (s *service) Cancel(ctx context.Context, id, owner uuid.UUID) error {
	return uploadError(s.repo.Cancel(ctx, id, owner))
}

func (s *service) Finalize(ctx context.Context, videoID, ownerID uuid.UUID) (*VideoResponse, error) {
	a, row, err := s.repo.Claim(ctx, videoID, ownerID)
	if err != nil {
		return nil, uploadError(err)
	}
	if row == nil {
		// Once claimed, a lost HTTP connection must not strand the verification lease.
		work, cancel := context.WithDeadline(context.WithoutCancel(ctx), *a.LeaseUntil)
		defer cancel()
		key, verificationErr := s.verifyAndCopy(work, a)
		var oldKey string
		row, oldKey, err = s.repo.Finish(work, a, key, verificationErr, s.limits)
		if err != nil {
			return nil, uploadError(err)
		}
		if oldKey != "" {
			s.purge(work, oldKey)
		}
	}
	return ptr(mapVideo(*row, s.playbackURL(ctx, row.StorageKey))), nil
}

func (s *service) verifyAndCopy(ctx context.Context, a *generated.VideoUploadAttempt) (string, error) {
	head, err := s.store.Head(ctx, a.StagingKey)
	if err != nil {
		s.log.WarnContext(ctx, "video HEAD failed", "attempt_id", a.ID, "error", err)
		return "", errRetry
	}
	if head.SizeBytes != a.SizeBytes || head.ContentType == "" || head.ContentType != a.ContentType || strings.TrimSpace(head.ETag) == "" {
		return "", fmt.Errorf("%w: uploaded video does not match the reservation", apierr.ErrInvalidInput)
	}
	key := fmt.Sprintf("videos/%s/%s.%s", a.ID, uuid.New(), allowedContentTypes[a.ContentType])
	if err := s.repo.PrepareCopy(ctx, a, key); err != nil {
		if errors.Is(err, errConflict) || errors.Is(err, gorm.ErrRecordNotFound) {
			return "", err
		}
		s.log.WarnContext(ctx, "video copy preparation failed", "attempt_id", a.ID, "error", err)
		return "", errRetry
	}
	if err := s.store.Copy(ctx, a.StagingKey, key, head.ETag); err != nil {
		s.log.WarnContext(ctx, "video copy failed", "attempt_id", a.ID, "error", err)
		if errors.Is(err, storage.ErrSourceChanged) {
			return "", fmt.Errorf("%w: uploaded video changed", apierr.ErrInvalidInput)
		}
		return "", errRetry
	}
	return key, nil
}

func (s *service) ListForSession(ctx context.Context, sessionID, ownerID uuid.UUID) ([]VideoResponse, error) {
	rows, err := s.repo.ListBySession(ctx, sessionID, ownerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []VideoResponse{}, nil
		}
		return nil, fmt.Errorf("list session videos: %w", err)
	}

	out := make([]VideoResponse, 0, len(rows))
	for _, row := range rows {
		var playback *string
		if row.Status == models.VideoReady {
			playback = s.playbackURL(ctx, row.StorageKey)
		}
		out = append(out, mapVideo(row, playback))
	}
	return out, nil
}

func (s *service) MarkReviewed(ctx context.Context, videoID, reviewerID uuid.UUID) (*VideoResponse, error) {
	row, err := s.repo.MarkReviewed(ctx, videoID, reviewerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierr.ErrNotFound
		}
		return nil, fmt.Errorf("mark video reviewed: %w", err)
	}

	resp := mapVideo(*row, s.playbackURL(ctx, row.StorageKey))
	return &resp, nil
}

func (s *service) UpdateNote(ctx context.Context, videoID, ownerID uuid.UUID, in UpdateVideoRequest) (*VideoResponse, error) {
	if err := validateVideoNote(in.Note); err != nil {
		return nil, err
	}

	updated, err := s.repo.UpdateNote(ctx, videoID, ownerID, in.Note)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierr.ErrNotFound
		}
		return nil, fmt.Errorf("update note: %w", err)
	}

	var playback *string
	if updated.Status == models.VideoReady {
		playback = s.playbackURL(ctx, updated.StorageKey)
	}
	return ptr(mapVideo(*updated, playback)), nil
}

func (s *service) Delete(ctx context.Context, videoID, ownerID uuid.UUID) error {
	key, err := s.repo.SoftDelete(ctx, videoID, ownerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apierr.ErrNotFound
		}
		return fmt.Errorf("delete video: %w", err)
	}
	s.purge(ctx, key)
	return nil
}

func (s *service) purge(ctx context.Context, key string) {
	if err := s.store.Delete(ctx, key); err != nil {
		s.log.WarnContext(ctx, "video deletion queued for retry", "key", key, "error", err)
		return
	}
	if err := s.repo.Deleted(ctx, key); err != nil {
		s.log.WarnContext(ctx, "video deletion acknowledgement failed", "key", key, "error", err)
	}
}

func (s *service) playbackURL(ctx context.Context, key string) *string {
	url, err := s.store.PresignGet(ctx, key, playbackURLTTL)
	if err != nil {
		s.log.WarnContext(ctx, "failed to presign playback url", slog.String("key", key), slog.Any("error", err))
		return nil
	}
	return &url
}

func ptr[T any](v T) *T { return &v }

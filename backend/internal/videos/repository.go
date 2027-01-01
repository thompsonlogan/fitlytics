package videos

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/repoauth"
)

var ErrQuotaExceeded = errors.New("video quota exceeded")

type quotaError struct {
	limit             int
	aboveLimit        bool
	retryAfterSeconds int64 // positive only for the rolling 24-hour limit
}

func (e *quotaError) Error() string { return ErrQuotaExceeded.Error() }
func (e *quotaError) Unwrap() error { return ErrQuotaExceeded }

type Repository interface {
	GetSessionOwner(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error)
	GetVideoOwner(ctx context.Context, videoID uuid.UUID) (uuid.UUID, error)

	MarkReviewed(ctx context.Context, videoID, reviewerID uuid.UUID) (*generated.SetVideo, error)

	Reserve(ctx context.Context, a *generated.VideoUploadAttempt, limits Limits, replacePending *uuid.UUID) (*generated.VideoUploadAttempt, error)
	Claim(ctx context.Context, id, owner uuid.UUID) (*generated.VideoUploadAttempt, *generated.SetVideo, error)
	PrepareCopy(ctx context.Context, a *generated.VideoUploadAttempt, key string) error
	Finish(ctx context.Context, a *generated.VideoUploadAttempt, key string, failure error, limits Limits) (*generated.SetVideo, string, error)
	Cancel(ctx context.Context, id, owner uuid.UUID) error
	Deleted(ctx context.Context, key string) error
	UpdateNote(ctx context.Context, videoID, ownerID uuid.UUID, note *string) (*generated.SetVideo, error)
	SoftDelete(ctx context.Context, videoID, ownerID uuid.UUID) (storageKey string, err error)
	ListBySession(ctx context.Context, sessionID, ownerID uuid.UUID) ([]generated.SetVideo, error)
}

type repository struct {
	db *gorm.DB
	q  *query.Query
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db, q: query.Use(db)}
}

func (r *repository) GetSessionOwner(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error) {
	return repoauth.SessionOwner(ctx, r.q, sessionID)
}

func (r *repository) GetVideoOwner(ctx context.Context, videoID uuid.UUID) (uuid.UUID, error) {
	return repoauth.VideoOwner(ctx, r.q, videoID)
}

func (r *repository) MarkReviewed(ctx context.Context, videoID, reviewerID uuid.UUID) (*generated.SetVideo, error) {
	v := r.q.SetVideo

	res, err := v.WithContext(ctx).
		Where(v.ID.Eq(videoID), v.Status.Eq(models.VideoReady), v.ReviewedAt.IsNull()).
		UpdateSimple(
			v.ReviewedAt.Value(time.Now()),
			v.ReviewedByUserID.Value(reviewerID),
		)
	if err != nil {
		return nil, fmt.Errorf("mark video reviewed: %w", err)
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	return v.WithContext(ctx).Where(v.ID.Eq(videoID)).First()
}

func (r *repository) UpdateNote(ctx context.Context, videoID, ownerID uuid.UUID, note *string) (*generated.SetVideo, error) {
	sv := r.q.SetVideo

	if _, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID), sv.UserID.Eq(ownerID)).First(); err != nil {
		return nil, err
	}

	var assign field.AssignExpr
	if note == nil {
		assign = sv.Note.Null()
	} else {
		assign = sv.Note.Value(*note)
	}
	if _, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID)).UpdateSimple(assign); err != nil {
		return nil, fmt.Errorf("update note: %w", err)
	}
	return sv.WithContext(ctx).Where(sv.ID.Eq(videoID)).First()
}

func (r *repository) ListBySession(ctx context.Context, sessionID, ownerID uuid.UUID) ([]generated.SetVideo, error) {
	ss := r.q.Session
	if _, err := ss.WithContext(ctx).Where(ss.ID.Eq(sessionID), ss.UserID.Eq(ownerID)).First(); err != nil {
		return nil, err
	}

	sv := r.q.SetVideo
	sl := r.q.SetLog
	se := r.q.SessionExercise

	rows, err := sv.WithContext(ctx).
		Join(&generated.SetLog{}, sl.ID.EqCol(sv.SetLogID)).
		Join(&generated.SessionExercise{}, se.ID.EqCol(sl.SessionExerciseID)).
		Where(se.SessionID.Eq(sessionID), sv.UserID.Eq(ownerID)).
		Find()
	if err != nil {
		return nil, fmt.Errorf("list session videos: %w", err)
	}

	out := make([]generated.SetVideo, len(rows))
	for i, row := range rows {
		out[i] = *row
	}
	return out, nil
}

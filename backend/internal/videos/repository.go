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

var errNoLongerPending = errors.New("video is no longer pending")

type Repository interface {
	GetSessionOwner(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error)
	GetVideoOwner(ctx context.Context, videoID uuid.UUID) (uuid.UUID, error)

	MarkReviewed(ctx context.Context, videoID, reviewerID uuid.UUID) (*generated.SetVideo, error)

	VerifySetLogOwned(ctx context.Context, sessionID, setLogID, ownerID uuid.UUID) error
	CreateUpload(ctx context.Context, ownerID uuid.UUID, row *generated.SetVideo, maxPerUser, maxPerDay int) (oldStorageKey string, err error)
	GetOwned(ctx context.Context, videoID, ownerID uuid.UUID) (*generated.SetVideo, error)
	MarkReady(ctx context.Context, videoID uuid.UUID, sizeBytes int64) (*generated.SetVideo, error)
	MarkFailed(ctx context.Context, videoID uuid.UUID) error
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

func lockUserVideoQuota(ctx context.Context, tx *gorm.DB, ownerID uuid.UUID) error {
	return tx.WithContext(ctx).
		Exec("select pg_advisory_xact_lock(hashtextextended(?::text, 0))", ownerID.String()).
		Error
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

func (r *repository) VerifySetLogOwned(ctx context.Context, sessionID, setLogID, ownerID uuid.UUID) error {
	_, err := repoauth.SetLogOwnedBySession(ctx, r.q, sessionID, setLogID, ownerID)
	return err
}

func (r *repository) CreateUpload(ctx context.Context, ownerID uuid.UUID, row *generated.SetVideo, maxPerUser, maxPerDay int) (string, error) {
	var oldKey string

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := query.Use(tx)
		sv := q.SetVideo

		if err := lockUserVideoQuota(ctx, tx, ownerID); err != nil {
			return fmt.Errorf("lock user video quota: %w", err)
		}

		var existing *generated.SetVideo
		existing, err := sv.WithContext(ctx).Where(sv.SetLogID.Eq(row.SetLogID)).First()
		switch {
		case err == nil:
		case errors.Is(err, gorm.ErrRecordNotFound):
			// nothing to replace
		default:
			return fmt.Errorf("lookup existing video: %w", err)
		}

		total, err := sv.WithContext(ctx).
			Where(sv.UserID.Eq(ownerID), sv.Status.Neq(models.VideoFailed)).
			Count()
		if err != nil {
			return fmt.Errorf("count user videos: %w", err)
		}
		activeAfterReplacement := int(total)
		if existing != nil && existing.Status != models.VideoFailed {
			activeAfterReplacement--
		}
		if activeAfterReplacement < 0 {
			activeAfterReplacement = 0
		}
		if activeAfterReplacement >= maxPerUser {
			return &quotaError{limit: maxPerUser, aboveLimit: total > int64(maxPerUser)}
		}

		// Include failed and soft-deleted reservations. The Nth newest attempt
		// sets the next opening even when the configured limit has decreased.
		var retryAfter int64
		err = tx.Raw(`
            SELECT ceil(extract(epoch FROM created_at + interval '24 hours' - statement_timestamp()))::bigint
            FROM set_videos
            WHERE user_id = ? AND created_at > statement_timestamp() - interval '24 hours'
            ORDER BY created_at DESC
            LIMIT 1 OFFSET ?`, ownerID, maxPerDay-1).Scan(&retryAfter).Error
		if err != nil {
			return fmt.Errorf("check daily video limit: %w", err)
		}
		if retryAfter > 0 {
			return &quotaError{limit: maxPerDay, retryAfterSeconds: retryAfter}
		}

		if existing != nil {
			oldKey = existing.StorageKey
			if _, derr := sv.WithContext(ctx).Where(sv.ID.Eq(existing.ID)).Delete(); derr != nil {
				return fmt.Errorf("soft-delete existing video: %w", derr)
			}
		}

		if err := sv.WithContext(ctx).Create(row); err != nil {
			return fmt.Errorf("insert video: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return oldKey, nil
}

func (r *repository) GetOwned(ctx context.Context, videoID, ownerID uuid.UUID) (*generated.SetVideo, error) {
	sv := r.q.SetVideo
	return sv.WithContext(ctx).Where(sv.ID.Eq(videoID), sv.UserID.Eq(ownerID)).First()
}

func (r *repository) MarkReady(ctx context.Context, videoID uuid.UUID, sizeBytes int64) (*generated.SetVideo, error) {
	sv := r.q.SetVideo
	result, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID), sv.Status.Eq(models.VideoPending)).
		UpdateSimple(sv.Status.Value(models.VideoReady), sv.SizeBytes.Value(sizeBytes))
	if err != nil {
		return nil, fmt.Errorf("mark ready: %w", err)
	}
	if result.RowsAffected == 0 {
		return nil, errNoLongerPending
	}
	return sv.WithContext(ctx).Where(sv.ID.Eq(videoID)).First()
}

func (r *repository) MarkFailed(ctx context.Context, videoID uuid.UUID) error {
	sv := r.q.SetVideo
	result, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID), sv.Status.Eq(models.VideoPending)).
		UpdateSimple(sv.Status.Value(models.VideoFailed))
	if err != nil {
		return fmt.Errorf("mark failed: %w", err)
	}
	if result.RowsAffected == 0 {
		return errNoLongerPending
	}
	return nil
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

func (r *repository) SoftDelete(ctx context.Context, videoID, ownerID uuid.UUID) (string, error) {
	sv := r.q.SetVideo

	row, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID), sv.UserID.Eq(ownerID)).First()
	if err != nil {
		return "", err
	}
	if _, err := sv.WithContext(ctx).Where(sv.ID.Eq(videoID)).Delete(); err != nil {
		return "", fmt.Errorf("soft-delete video: %w", err)
	}
	return row.StorageKey, nil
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

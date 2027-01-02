package videos

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
)

const (
	verificationTTL = 2 * time.Minute
	finalizeGrace   = 15 * time.Minute
)

var (
	errConflict   = errors.New("upload is no longer available or request ID was reused")
	errBusy       = errors.New("upload verification in progress")
	errInProgress = errors.New("upload already in progress")
	errRetry      = errors.New("upload could not be verified yet")
	errPaused     = errors.New("uploads are paused")
)

type uploadTx struct {
	ctx context.Context
	q   *query.Query
	now time.Time
}

// Replicas must use the same clock for grants, leases and inventory cutoffs.
func databaseTime(db *gorm.DB) (time.Time, error) {
	var now time.Time
	err := db.Raw("select clock_timestamp()").Scan(&now).Error
	return now, err
}

// Use the same PostgreSQL lock namespace as withOwner without waiting while holding row locks.
func tryTransactionLock(db *gorm.DB, key string) (bool, error) {
	var locked bool
	err := db.Raw("select pg_try_advisory_xact_lock(hashtextextended(?::text, 0))", key).Scan(&locked).Error
	return locked, err
}

func (r *repository) withOwner(ctx context.Context, owner uuid.UUID, fn func(*uploadTx) error) error {
	return r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		// Read database time after the advisory lock wait. PostgreSQL now() predates it.
		var now time.Time
		if err := db.Raw("select clock_timestamp() from pg_advisory_xact_lock(hashtextextended(?::text, 0))", owner.String()).Scan(&now).Error; err != nil {
			return err
		}
		return fn(&uploadTx{ctx, query.Use(db), now})
	})
}

func (tx *uploadTx) target(a *generated.VideoUploadAttempt, limit int) (*generated.SetVideo, error) {
	sl, se, ss := tx.q.SetLog, tx.q.SessionExercise, tx.q.Session
	_, err := sl.WithContext(tx.ctx).
		Join(&generated.SessionExercise{}, se.ID.EqCol(sl.SessionExerciseID)).
		Join(&generated.Session{}, ss.ID.EqCol(se.SessionID)).
		Where(sl.ID.Eq(a.SetLogID), sl.UserID.Eq(a.UserID), ss.ID.Eq(a.SessionID), ss.UserID.Eq(a.UserID), ss.DeletedAt.IsNull()).
		Clauses(clause.Locking{Strength: clause.LockingStrengthShare}).First()
	if err != nil {
		return nil, err
	}
	v := tx.q.SetVideo
	old, err := v.WithContext(tx.ctx).Where(v.SetLogID.Eq(a.SetLogID), v.UserID.Eq(a.UserID)).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		old = nil
	} else if err != nil {
		return nil, err
	}
	count, err := v.WithContext(tx.ctx).Where(v.UserID.Eq(a.UserID), v.Status.Eq(models.VideoReady)).Count()
	if err != nil {
		return nil, err
	}
	if count > int64(limit) || (count == int64(limit) && old == nil) {
		return nil, &quotaError{limit: limit, aboveLimit: count > int64(limit)}
	}
	return old, nil
}

func (tx *uploadTx) active(owner uuid.UUID) (*generated.VideoUploadAttempt, error) {
	t := tx.q.VideoUploadAttempt
	a, err := t.WithContext(tx.ctx).Where(t.UserID.Eq(owner), t.State.In(models.UploadPending, models.UploadVerifying)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return a, err
}

func (tx *uploadTx) checkDaily(owner uuid.UUID, limit int) error {
	t := tx.q.VideoUploadAttempt
	cutoff := tx.now.Add(-24 * time.Hour)
	rows, err := t.WithContext(tx.ctx).Select(t.CreatedAt).
		Where(t.UserID.Eq(owner), t.CreatedAt.Gt(cutoff)).
		Order(t.CreatedAt.Desc()).Offset(limit - 1).Limit(1).Find()
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return &quotaError{limit: limit, retryAfterSeconds: int64(math.Ceil(rows[0].CreatedAt.Sub(cutoff).Seconds()))}
}

type pendingUploadError struct{ id uuid.UUID }

func (e *pendingUploadError) Error() string { return errInProgress.Error() }
func (e *pendingUploadError) Unwrap() error { return errInProgress }

func (r *repository) Reserve(ctx context.Context, a *generated.VideoUploadAttempt, limits Limits, replacePending *uuid.UUID) (*generated.VideoUploadAttempt, error) {
	err := r.withOwner(ctx, a.UserID, func(tx *uploadTx) error {
		t := tx.q.VideoUploadAttempt
		previous, err := t.WithContext(ctx).Where(t.UserID.Eq(a.UserID), t.RequestID.Eq(a.RequestID)).First()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		replay := err == nil
		if replay && (previous.Fingerprint != a.Fingerprint || previous.SetLogID != a.SetLogID || previous.SessionID != a.SessionID ||
			previous.State != models.UploadPending || !tx.now.Before(previous.GrantExpiresAt)) {
			return errConflict
		}
		old, err := tx.target(a, limits.MaxPerUser)
		if err != nil {
			return err
		}
		if replay {
			if !matchesTarget(previous, old) {
				return errConflict
			}
			a = previous
			return nil
		}
		if old != nil {
			a.PreviousVideoID = &old.ID
		}
		active, err := tx.active(a.UserID)
		if err != nil {
			return err
		}
		if replacePending != nil && (active == nil || active.ID != *replacePending) {
			return errConflict
		}
		if active != nil {
			state := models.UploadExpired
			if tx.now.Before(active.FinalizeBy) {
				if active.LeaseUntil != nil && tx.now.Before(*active.LeaseUntil) {
					return errInProgress
				}
				if replacePending == nil {
					return &pendingUploadError{id: active.ID}
				}
				state = models.UploadCanceled
			}
			if err := tx.settle(active, state); err != nil {
				return err
			}
		}
		if err := tx.checkDaily(a.UserID, limits.MaxPerDay); err != nil {
			return err
		}
		a.CreatedAt = tx.now
		a.GrantExpiresAt = tx.now.Add(uploadURLTTL)
		a.FinalizeBy = a.GrantExpiresAt.Add(finalizeGrace)
		a.State = models.UploadPending
		if err := t.WithContext(ctx).Create(a); err != nil {
			return err
		}
		return tx.record(a, a.StagingKey, models.VideoKindStaging, a.FinalizeBy)
	})
	return a, err
}

func matchesTarget(a *generated.VideoUploadAttempt, old *generated.SetVideo) bool {
	if old == nil {
		return a.PreviousVideoID == nil
	}
	return a.PreviousVideoID != nil && *a.PreviousVideoID == old.ID
}

func (tx *uploadTx) record(a *generated.VideoUploadAttempt, key, kind string, after time.Time) error {
	return tx.q.VideoObject.WithContext(tx.ctx).Create(&generated.VideoObject{
		StorageKey: key, AttemptID: &a.ID, Kind: kind, SizeBytes: &a.SizeBytes, State: models.VideoObjectReserved, DeleteAfter: after,
	})
}

func (tx *uploadTx) attempt(id, owner uuid.UUID) (*generated.VideoUploadAttempt, error) {
	t := tx.q.VideoUploadAttempt
	return t.WithContext(tx.ctx).Where(t.ID.Eq(id), t.UserID.Eq(owner)).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).First()
}

func (r *repository) Claim(ctx context.Context, id, owner uuid.UUID) (*generated.VideoUploadAttempt, *generated.SetVideo, error) {
	var a *generated.VideoUploadAttempt
	var ready *generated.SetVideo
	var outcome error
	err := r.withOwner(ctx, owner, func(tx *uploadTx) error {
		v := tx.q.SetVideo
		row, err := v.WithContext(ctx).Where(v.ID.Eq(id), v.UserID.Eq(owner), v.Status.Eq(models.VideoReady)).First()
		if err == nil {
			ready = row
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		a, err = tx.attempt(id, owner)
		if err != nil {
			return err
		}
		if a.State != models.UploadPending && a.State != models.UploadVerifying {
			return errConflict
		}
		if !tx.now.Before(a.FinalizeBy) {
			outcome = errConflict
			return tx.settle(a, models.UploadExpired)
		}
		if a.LeaseUntil != nil {
			if tx.now.Before(*a.LeaseUntil) {
				return errBusy
			}
			if err := tx.retireReserved(a, true); err != nil {
				return err
			}
		}
		deadline := tx.now.Add(verificationTTL)
		if a.FinalizeBy.Before(deadline) {
			deadline = a.FinalizeBy
		}
		a.State = models.UploadVerifying
		a.Generation++
		a.LeaseUntil = &deadline
		t := tx.q.VideoUploadAttempt
		_, err = t.WithContext(ctx).Where(t.ID.Eq(id)).UpdateSimple(t.State.Value(a.State), t.Generation.Value(a.Generation), t.LeaseUntil.Value(deadline))
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return a, ready, outcome
}

func (tx *uploadTx) checkLease(a *generated.VideoUploadAttempt) error {
	current, err := tx.attempt(a.ID, a.UserID)
	if err != nil {
		return err
	}
	if current.State != models.UploadVerifying || a.Generation != current.Generation || !tx.now.Before(*current.LeaseUntil) || !tx.now.Before(current.FinalizeBy) {
		return errConflict
	}
	return nil
}

func (r *repository) PrepareCopy(ctx context.Context, a *generated.VideoUploadAttempt, key string) error {
	return r.withOwner(ctx, a.UserID, func(tx *uploadTx) error {
		if err := tx.checkLease(a); err != nil {
			return err
		}
		return tx.record(a, key, models.VideoKindPermanent, a.LeaseUntil.Add(finalizeGrace))
	})
}

func (r *repository) Finish(ctx context.Context, a *generated.VideoUploadAttempt, key string, failure error, limits Limits) (*generated.SetVideo, error) {
	ctx, cancel := context.WithDeadline(ctx, *a.LeaseUntil)
	defer cancel()
	var row *generated.SetVideo
	err := r.withOwner(ctx, a.UserID, func(tx *uploadTx) error {
		if err := tx.checkLease(a); err != nil {
			return err
		}
		if failure != nil {
			if errors.Is(failure, errRetry) {
				return tx.settle(a, models.UploadPending)
			}
			return tx.settle(a, models.UploadFailed)
		}
		old, err := tx.target(a, limits.MaxPerUser)
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrQuotaExceeded) {
			failure = err
			return tx.settle(a, models.UploadFailed)
		}
		if err != nil {
			return err
		}
		if !matchesTarget(a, old) || a.SizeBytes > limits.MaxBytes {
			failure = errConflict
			return tx.settle(a, models.UploadFailed)
		}
		if old != nil {
			if err := tx.remove(old); err != nil {
				return err
			}
		}
		obj := tx.q.VideoObject
		result, err := obj.WithContext(ctx).Where(obj.StorageKey.Eq(key), obj.AttemptID.Eq(a.ID), obj.Kind.Eq(models.VideoKindPermanent), obj.State.Eq(models.VideoObjectReserved)).
			UpdateSimple(obj.State.Value(models.VideoObjectLive), obj.DeleteAfter.Value(tx.now))
		if err != nil {
			return err
		}
		if result.RowsAffected != 1 {
			return errConflict
		}
		row = attemptVideo(a)
		row.Status = models.VideoReady
		row.StorageKey = key
		if err := tx.q.SetVideo.WithContext(ctx).Create(row); err != nil {
			return err
		}
		return tx.settle(a, models.UploadPublished)
	})
	if err != nil {
		return nil, err
	}
	return row, failure
}

func (tx *uploadTx) settle(a *generated.VideoUploadAttempt, state string) error {
	t := tx.q.VideoUploadAttempt
	changes := []field.AssignExpr{t.State.Value(state), t.LeaseUntil.Null()}
	if state != models.UploadPending {
		changes = append(changes, t.Note.Null(), t.OriginalName.Null(), t.DurationSec.Null())
	}
	result, err := t.WithContext(tx.ctx).Where(t.ID.Eq(a.ID), t.Generation.Eq(a.Generation), t.State.In(models.UploadPending, models.UploadVerifying)).UpdateSimple(changes...)
	if err != nil {
		return err
	}
	if result.RowsAffected != 1 {
		return errConflict
	}
	return tx.retireReserved(a, state == models.UploadPending)
}

func (tx *uploadTx) retireReserved(a *generated.VideoUploadAttempt, copiesOnly bool) error {
	obj := tx.q.VideoObject
	rows, err := obj.WithContext(tx.ctx).Where(obj.AttemptID.Eq(a.ID), obj.State.Eq(models.VideoObjectReserved)).Find()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if copiesOnly && row.Kind == models.VideoKindStaging {
			continue
		}
		if err := tx.enqueue(row.StorageKey, row.DeleteAfter); err != nil {
			return err
		}
	}
	return nil
}

func (tx *uploadTx) enqueue(key string, due time.Time) error {
	obj := tx.q.VideoObject
	result, err := obj.WithContext(tx.ctx).Where(obj.StorageKey.Eq(key), obj.State.In(models.VideoObjectLive, models.VideoObjectReserved)).UpdateSimple(obj.State.Value(models.VideoObjectRetired))
	if err != nil {
		return err
	}
	if result.RowsAffected != 1 {
		return errConflict
	}
	return tx.q.VideoDeleteJob.WithContext(tx.ctx).Create(&generated.VideoDeleteJob{StorageKey: key, DueAt: due})
}

func (tx *uploadTx) remove(row *generated.SetVideo) error {
	o := tx.q.VideoObject
	obj, err := o.WithContext(tx.ctx).Where(o.StorageKey.Eq(row.StorageKey), o.State.Eq(models.VideoObjectLive)).Take()
	if err != nil {
		return err
	}
	due := tx.now
	if obj.DeleteAfter.After(due) {
		due = obj.DeleteAfter
	}
	if err := tx.enqueue(row.StorageKey, due); err != nil {
		return err
	}
	v := tx.q.SetVideo
	result, err := v.WithContext(tx.ctx).Where(v.ID.Eq(row.ID)).Delete()
	if err != nil {
		return err
	}
	if result.RowsAffected != 1 {
		return errConflict
	}
	return nil
}

func (r *repository) Cancel(ctx context.Context, id, owner uuid.UUID) error {
	return r.withOwner(ctx, owner, func(tx *uploadTx) error {
		a, err := tx.attempt(id, owner)
		if err != nil {
			return err
		}
		switch a.State {
		case models.UploadPending, models.UploadVerifying:
			return tx.settle(a, models.UploadCanceled)
		case models.UploadPublished:
			return errConflict
		default:
			return nil
		}
	})
}

func (r *repository) SoftDelete(ctx context.Context, id, owner uuid.UUID) error {
	return r.withOwner(ctx, owner, func(tx *uploadTx) error {
		v := tx.q.SetVideo
		row, err := v.WithContext(ctx).Where(v.ID.Eq(id), v.UserID.Eq(owner)).First()
		if err != nil {
			return err
		}
		active, err := tx.active(owner)
		if err != nil {
			return err
		}
		if active != nil && active.SetLogID == row.SetLogID {
			if err := tx.settle(active, models.UploadCanceled); err != nil {
				return err
			}
		}
		return tx.remove(row)
	})
}

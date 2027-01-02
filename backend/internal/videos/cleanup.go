package videos

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/thompsonlogan/fitlytics/backend/internal/config"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

const cleanupBatch = 25
const cleanupLease = time.Minute
const storageTimeout = 20 * time.Second

type cleanupWorker struct {
	db      *gorm.DB
	store   storage.CleanupStore
	cfg     config.VideoCleanup
	log     *slog.Logger
	started time.Time
}

// RunCleanup polls immediately on API startup and then at the configured interval until shutdown.
func RunCleanup(ctx context.Context, db *gorm.DB, store storage.CleanupStore, cfg config.VideoCleanup, log *slog.Logger) {
	// Inventory SQL can contain untrusted object names and continuation tokens.
	w := cleanupWorker{db: db.Session(&gorm.Session{Logger: logger.Discard}), store: store, cfg: cfg, log: log}
	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := w.tick(ctx); err != nil && ctx.Err() == nil {
			log.Error("video cleanup paused", "error_type", failureCode(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *cleanupWorker) tick(ctx context.Context) error {
	if w.started.IsZero() {
		var err error
		w.started, err = databaseTime(w.db.WithContext(ctx))
		if err != nil {
			return err
		}
	}
	if err := w.inventory(ctx); err != nil {
		return err
	}
	if w.cfg.DryRun {
		return nil
	}
	if err := w.authorized(ctx); err != nil {
		return err
	}
	if err := w.sweep(ctx); err != nil {
		return err
	}
	if err := w.requeueLate(ctx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	for i := 0; i < w.cfg.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := i; n < cleanupBatch && ctx.Err() == nil; n += w.cfg.Concurrency {
				job, err := w.claim(ctx)
				if err != nil {
					w.log.Error("video delete claim failed", "reason", failureCode(err))
					return
				}
				if job == nil {
					return
				}
				if err := w.process(ctx, job); err != nil {
					w.log.Error("video delete acknowledgement failed", "reason", failureCode(err))
					return
				}
			}
		}()
	}
	wg.Wait()
	return ctx.Err()
}

func (w *cleanupWorker) sweep(ctx context.Context) error {
	return w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		tx := uploadTx{ctx: ctx, q: query.Use(db), now: now}
		a := tx.q.VideoUploadAttempt
		attempts, err := a.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(field.Or(field.And(a.State.Eq(models.UploadPending), a.FinalizeBy.Lte(now)),
				field.And(a.State.Eq(models.UploadVerifying), a.LeaseUntil.Lte(now)))).
			Order(a.FinalizeBy).Limit(cleanupBatch).Find()
		if err != nil {
			return err
		}
		for _, a := range attempts {
			locked, err := tryTransactionLock(db, a.UserID.String())
			if err != nil {
				return err
			}
			if !locked {
				continue
			}
			state := models.UploadExpired
			if tx.now.Before(a.FinalizeBy) {
				state = models.UploadPending
			}
			if err := tx.settle(a, state); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *cleanupWorker) claim(ctx context.Context) (*generated.VideoDeleteJob, error) {
	var job *generated.VideoDeleteJob
	err := w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		j := query.Use(db).VideoDeleteJob
		job, err = j.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(field.Or(field.And(j.State.Eq(models.VideoDeletePending), j.DueAt.Lte(now)),
				field.And(j.State.Eq(models.VideoDeleteRunning), j.LeaseUntil.Lte(now)))).
			Order(j.DueAt).Take()
		if err != nil {
			return err
		}
		job.Generation++
		job.State = models.VideoDeleteRunning
		job.LeaseUntil = ptr(now.Add(cleanupLease))
		_, err = j.WithContext(ctx).Where(j.StorageKey.Eq(job.StorageKey)).UpdateSimple(
			j.Generation.Value(job.Generation), j.State.Value(job.State), j.LeaseUntil.Value(*job.LeaseUntil))
		return err
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return job, err
}

func validUUID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func recognized(o *generated.VideoObject, a *generated.VideoUploadAttempt) bool {
	if o.Kind == models.VideoKindStaging {
		if a == nil || o.StorageKey != a.StagingKey {
			return false
		}
		suffix, ok := strings.CutPrefix(o.StorageKey, storage.StagingPrefix+a.ID.String()+"/")
		return ok && validUUID(suffix)
	}
	var prefix string
	switch o.Kind {
	case models.VideoKindLegacy:
		if o.LegacyOwnerID == nil || o.AttemptID != nil {
			return false
		}
		prefix = storage.LegacyUserPrefix + o.LegacyOwnerID.String() + "/" + storage.LegacyVideoFolder + "/"
	case models.VideoKindPermanent:
		if a == nil || o.AttemptID == nil || *o.AttemptID != a.ID {
			return false
		}
		prefix = storage.PermanentPrefix + a.ID.String() + "/"
	default:
		return false
	}
	file, ok := strings.CutPrefix(o.StorageKey, prefix)
	name, ext, hasExt := strings.Cut(file, ".")
	if !ok || !hasExt || !validUUID(name) || ext == "" {
		return false
	}
	if o.Kind == models.VideoKindPermanent {
		return allowedContentTypes[a.ContentType] == ext
	}
	for _, allowed := range allowedContentTypes {
		if ext == allowed {
			return true
		}
	}
	return false
}

var errUnsafe = errors.New("unsafe video object")
var errInventory = errors.New("inventory approval required")

func (w *cleanupWorker) check(ctx context.Context, job *generated.VideoDeleteJob) error {
	if err := w.authorized(ctx); err != nil {
		return err
	}
	db := w.db.WithContext(ctx)
	now, err := databaseTime(db)
	if err != nil {
		return err
	}
	q := query.Use(db)
	obj := q.VideoObject
	o, err := obj.WithContext(ctx).Where(obj.StorageKey.Eq(job.StorageKey), obj.State.Eq(models.VideoObjectRetired), obj.DeleteAfter.Lte(now)).Take()
	if err != nil {
		return err
	}
	var a *generated.VideoUploadAttempt
	if o.AttemptID != nil {
		attempts := q.VideoUploadAttempt
		a, err = attempts.WithContext(ctx).Where(attempts.ID.Eq(*o.AttemptID)).Take()
		if err != nil {
			return err
		}
		if a.State == models.UploadVerifying || (o.Kind == models.VideoKindStaging && a.State == models.UploadPending) {
			return errBusy
		}
	}
	if !recognized(o, a) {
		return errUnsafe
	}
	v := q.SetVideo
	refs, err := v.WithContext(ctx).Where(v.StorageKey.Eq(job.StorageKey)).Count()
	if err != nil {
		return err
	}
	if refs != 0 {
		return errUnsafe
	}
	now, err = databaseTime(db)
	if err != nil {
		return err
	}
	j := q.VideoDeleteJob
	_, err = j.WithContext(ctx).Where(j.StorageKey.Eq(job.StorageKey), j.Generation.Eq(job.Generation), j.State.Eq(models.VideoDeleteRunning), j.LeaseUntil.Gt(now.Add(storageTimeout))).Take()
	return err
}

func (w *cleanupWorker) process(ctx context.Context, job *generated.VideoDeleteJob) error {
	err := w.check(ctx, job)
	if err == nil {
		work, cancel := context.WithTimeout(ctx, storageTimeout)
		err = w.store.Delete(work, job.StorageKey)
		cancel()
		if errors.Is(err, storage.ErrNotFound) {
			err = nil
		}
	}
	if err != nil {
		w.log.Error("video deletion deferred", "reason", failureCode(err), "attempt", job.Attempts+1, "generation", job.Generation, "key_hash", fmt.Sprintf("%x", sha256.Sum256([]byte(job.StorageKey))))
	}
	return w.ack(ctx, job, err)
}

func failureCode(err error) string {
	var sqlErr interface{ SQLState() string }
	switch {
	case errors.As(err, &sqlErr):
		return "database_" + sqlErr.SQLState()
	case errors.Is(err, storage.ErrPermission):
		return "permission"
	case errors.Is(err, storage.ErrIncomplete):
		return "incomplete"
	case errors.Is(err, errUnsafe):
		return "unsafe"
	case errors.Is(err, errInventory):
		return "inventory"
	case errors.Is(err, errBusy):
		return "active_copy"
	default:
		return "transient"
	}
}

func (w *cleanupWorker) ack(ctx context.Context, job *generated.VideoDeleteJob, failure error) error {
	return w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		q := query.Use(db)
		j := q.VideoDeleteJob
		state := models.VideoDeleteDone
		changes := []field.AssignExpr{j.LeaseUntil.Null()}
		if failure == nil {
			changes = append(changes, j.LastFailure.Null())
		} else {
			attempts := job.Attempts
			if !errors.Is(failure, errBusy) && !errors.Is(failure, errInventory) {
				attempts++
			}
			state = models.VideoDeletePending
			if attempts >= 8 || errors.Is(failure, errUnsafe) {
				state = models.VideoDeleteQuarantined
			}
			delay := time.Minute << min(attempts, 7)
			due := now.Add(delay + rand.N(delay/2))
			changes = append(changes, j.Attempts.Value(attempts), j.LastFailure.Value(failureCode(failure)), j.DueAt.Value(due))
		}
		changes = append(changes, j.State.Value(state))
		res, err := j.WithContext(ctx).Where(j.StorageKey.Eq(job.StorageKey), j.Generation.Eq(job.Generation), j.State.Eq(models.VideoDeleteRunning), j.LeaseUntil.Gt(now)).UpdateSimple(changes...)
		if err != nil {
			return err
		}
		if res.RowsAffected != 1 {
			return errConflict
		}
		if failure != nil {
			return nil
		}
		o := q.VideoObject
		result, err := o.WithContext(ctx).Where(o.StorageKey.Eq(job.StorageKey), o.State.Eq(models.VideoObjectRetired)).UpdateSimple(o.State.Value(models.VideoObjectDeleted))
		if err != nil {
			return err
		}
		if result.RowsAffected != 1 {
			return errConflict
		}
		return nil
	})
}

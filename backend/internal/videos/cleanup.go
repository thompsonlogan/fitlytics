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
		if err := w.db.WithContext(ctx).Raw("select clock_timestamp()").Scan(&w.started).Error; err != nil {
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
		var attempts []generated.VideoUploadAttempt
		err := db.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("(state = 'pending' and finalize_by <= now()) or (state = 'verifying' and lease_until <= now())").
			Order("finalize_by").Limit(cleanupBatch).Find(&attempts).Error
		if err != nil {
			return err
		}
		tx := uploadTx{ctx: ctx, q: query.Use(db)}
		if err := db.Raw("select now()").Scan(&tx.now).Error; err != nil {
			return err
		}
		for _, a := range attempts {
			// Avoid racing an owner transaction that has read the attempt but not updated it.
			var locked bool
			if err := db.Raw("select pg_try_advisory_xact_lock(hashtextextended(?::text, 0))", a.UserID.String()).Scan(&locked).Error; err != nil {
				return err
			}
			if !locked {
				continue
			}
			state := models.UploadExpired
			if tx.now.Before(a.FinalizeBy) {
				state = models.UploadPending
			}
			if err := tx.settle(&a, state); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *cleanupWorker) claim(ctx context.Context) (*generated.VideoDeleteJob, error) {
	var job generated.VideoDeleteJob
	err := w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		res := db.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("(state = 'pending' and due_at <= now()) or (state = 'running' and lease_until <= now())").
			Order("due_at").Limit(1).Find(&job)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		job.Generation++
		job.State = models.VideoDeleteRunning
		return db.Model(&job).Clauses(clause.Returning{}).Updates(map[string]any{
			"generation": job.Generation, "state": job.State, "lease_until": gorm.Expr("now() + interval '1 minute'"),
		}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &job, err
}

func validUUID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func recognized(o *generated.VideoObject, a *generated.VideoUploadAttempt) bool {
	p := strings.Split(o.StorageKey, "/")
	if o.Kind == models.VideoKindStaging {
		return len(p) == 3 && p[0] == "staging" && p[1] == a.ID.String() && validUUID(p[2]) && o.StorageKey == a.StagingKey
	}
	name, ext, _ := strings.Cut(p[len(p)-1], ".")
	if !validUUID(name) || (ext != "mp4" && ext != "mov" && ext != "webm") {
		return false
	}
	if o.Kind == models.VideoKindLegacy {
		return len(p) == 4 && p[0] == "users" && o.LegacyOwnerID != nil && p[1] == o.LegacyOwnerID.String() && p[2] == "set-videos" && o.AttemptID == nil
	}
	return o.AttemptID != nil && o.Kind == models.VideoKindPermanent && len(p) == 3 && p[0] == "videos" && p[1] == a.ID.String() && allowedContentTypes[a.ContentType] == ext
}

var errUnsafe = errors.New("unsafe video object")
var errInventory = errors.New("inventory approval required")

func (w *cleanupWorker) check(ctx context.Context, job *generated.VideoDeleteJob) error {
	if err := w.authorized(ctx); err != nil {
		return err
	}
	db := w.db.WithContext(ctx)
	var o generated.VideoObject
	if err := db.Where("storage_key = ? and state = 'retired' and delete_after <= now()", job.StorageKey).Take(&o).Error; err != nil {
		return err
	}
	var a generated.VideoUploadAttempt
	if o.AttemptID != nil {
		if err := db.First(&a, *o.AttemptID).Error; err != nil {
			return err
		}
		if a.State == models.UploadVerifying || (o.Kind == models.VideoKindStaging && a.State == models.UploadPending) {
			return errBusy
		}
	}
	if !recognized(&o, &a) {
		return errUnsafe
	}
	v := query.Use(db).SetVideo
	refs, err := v.WithContext(ctx).Where(v.StorageKey.Eq(job.StorageKey)).Count()
	if err != nil {
		return err
	}
	if refs != 0 {
		return errUnsafe
	}
	return db.Where("storage_key = ? and generation = ? and state = 'running' and lease_until > now() + interval '20 seconds'", job.StorageKey, job.Generation).Take(&generated.VideoDeleteJob{}).Error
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
		j := db.Model(&generated.VideoDeleteJob{}).Where("storage_key = ? and generation = ? and state = 'running' and lease_until > now()", job.StorageKey, job.Generation)
		changes := map[string]any{"lease_until": nil, "last_failure": nil, "state": models.VideoDeleteDone}
		if failure != nil {
			attempts := job.Attempts
			if !errors.Is(failure, errBusy) && !errors.Is(failure, errInventory) {
				attempts++
			}
			changes["attempts"] = attempts
			changes["last_failure"] = failureCode(failure)
			changes["state"] = models.VideoDeletePending
			delay := 60 << min(attempts, 7)
			changes["due_at"] = gorm.Expr("now() + ? * interval '1 second'", delay+rand.IntN(delay/2))
			if attempts >= 8 || errors.Is(failure, errUnsafe) {
				changes["state"] = models.VideoDeleteQuarantined
			}
		}
		res := j.Updates(changes)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errConflict
		}
		if failure != nil {
			return nil
		}
		o := query.Use(db).VideoObject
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

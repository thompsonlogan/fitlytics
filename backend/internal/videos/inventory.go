package videos

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

const (
	inventoryInterval  = 24 * time.Hour
	inventoryFreshness = 26 * time.Hour
	findingLate        = "late"
	findingInspect     = "inspect"
	findingUnknown     = "unknown"
	findingReview      = "manual_review"
)

func (w *cleanupWorker) authorized(ctx context.Context) error {
	if w.cfg.DryRun || w.cfg.ApprovedRun == uuid.Nil || w.cfg.Target == "" {
		return errInventory
	}
	now, err := databaseTime(w.db.WithContext(ctx))
	if err != nil {
		return err
	}
	r := query.Use(w.db).VideoInventoryRun
	other := r.As("other")
	fresh := other.WithContext(ctx).Where(other.Target.Eq(w.cfg.Target), other.StartedAt.Gte(w.started), other.CompletedAt.Gt(now.Add(-inventoryFreshness)))
	unsafe := other.WithContext(ctx).Where(other.StartedAt.GteCol(r.StartedAt), field.Or(
		other.CompletedAt.IsNull(), other.Anomalies.Gt(0), other.Failure.IsNotNull(), other.Target.Neq(w.cfg.Target)))
	count, err := r.WithContext(ctx).Where(r.ID.Eq(w.cfg.ApprovedRun), r.Target.Eq(w.cfg.Target), r.CompletedAt.IsNotNull(), gen.Exists(fresh)).Not(gen.Exists(unsafe)).Count()
	if err != nil {
		return err
	}
	if count != 1 {
		return errInventory
	}
	return nil
}

func (w *cleanupWorker) claimPage(ctx context.Context) (*generated.VideoInventoryRun, error) {
	var claimed *generated.VideoInventoryRun
	err := w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		locked, err := tryTransactionLock(db, "fitlytics.video_inventory")
		if err != nil || !locked {
			return err
		}
		r := query.Use(db).VideoInventoryRun
		run, err := r.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Order(r.StartedAt.Desc()).Take()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		if run != nil {
			if run.Target != w.cfg.Target {
				return errInventory
			}
			if run.CompletedAt != nil && !run.StartedAt.Before(w.started) && now.Before(run.CompletedAt.Add(inventoryInterval)) {
				return nil
			}
			if run.LeaseUntil != nil && now.Before(*run.LeaseUntil) {
				return nil
			}
		}
		if run == nil || run.CompletedAt != nil {
			run = &generated.VideoInventoryRun{ID: uuid.New(), Target: w.cfg.Target, StartedAt: now}
			if err := r.WithContext(ctx).Create(run); err != nil {
				return err
			}
		}
		run.Generation++
		_, err = r.WithContext(ctx).Where(r.ID.Eq(run.ID)).UpdateSimple(r.Generation.Value(run.Generation), r.LeaseUntil.Value(now.Add(cleanupLease)))
		claimed = run
		return err
	})
	return claimed, err
}

func (w *cleanupWorker) inventory(ctx context.Context) error {
	run, err := w.claimPage(ctx)
	if err != nil || run == nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, storageTimeout)
	page, err := w.store.List(work, "", run.CursorToken)
	cancel()
	if err == nil && run.CursorToken != "" && page.Next == run.CursorToken {
		err = storage.ErrIncomplete
	}
	if err == nil {
		err = w.savePage(ctx, run, page)
	}
	if err == nil {
		return nil
	}
	// A failed listing is never evidence of absence. Restart on page one.
	r := query.Use(w.db).VideoInventoryRun
	_, resetErr := r.WithContext(ctx).Where(r.ID.Eq(run.ID), r.Generation.Eq(run.Generation), r.CompletedAt.IsNull()).
		UpdateSimple(r.Failure.Value(failureCode(err)), r.CursorToken.Value(""), r.Listed.Value(0), r.LeaseUntil.Null())
	if resetErr != nil {
		return errors.Join(err, resetErr)
	}
	return err
}

func (w *cleanupWorker) savePage(ctx context.Context, run *generated.VideoInventoryRun, page storage.InventoryPage) error {
	// All comparison queries must see the same ledger and live references.
	return w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		q := query.Use(db)
		r, i := q.VideoInventoryRun, q.VideoInventoryItem
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		current, err := r.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(r.ID.Eq(run.ID), r.Generation.Eq(run.Generation), r.LeaseUntil.Gt(now)).Take()
		if err != nil {
			return err
		}
		if current.Failure != nil {
			if _, err := i.WithContext(ctx).Where(i.RunID.Eq(run.ID)).Delete(); err != nil {
				return err
			}
		}
		items := make([]*generated.VideoInventoryItem, 0, len(page.Objects))
		for _, item := range page.Objects {
			items = append(items, &generated.VideoInventoryItem{RunID: run.ID, StorageKey: item.Key, SizeBytes: &item.Size})
		}
		if len(items) > 0 {
			if err := i.WithContext(ctx).Create(items...); err != nil {
				return err
			}
		}
		updates := []field.AssignExpr{r.CursorToken.Value(page.Next), r.Listed.Value(run.Listed + int64(len(items))), r.LeaseUntil.Null(), r.Failure.Null()}
		if page.Next == "" {
			if err := compareInventory(ctx, q, run, now); err != nil {
				return err
			}
			completed, err := databaseTime(db)
			if err != nil {
				return err
			}
			updates = append(updates, r.CompletedAt.Value(completed), r.Anomalies.Value(run.Anomalies), r.Stuck.Value(run.Stuck))
			w.log.Info("video inventory compared", "run", run.ID, "anomalies", run.Anomalies, "stuck", run.Stuck)
		}
		_, err = r.WithContext(ctx).Where(r.ID.Eq(run.ID)).UpdateSimple(updates...)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
}

// Apply the first matching finding to each key in the completed listing.
func compareInventory(ctx context.Context, q *query.Query, run *generated.VideoInventoryRun, now time.Time) error {
	i, r, o := q.VideoInventoryItem, q.VideoInventoryRun, q.VideoObject
	v, j, a := q.SetVideo, q.VideoDeleteJob, q.VideoUploadAttempt
	prev := i.As("previous")
	prior := prev.WithContext(ctx).Select(prev.StorageKey).Join(&generated.VideoInventoryRun{}, r.ID.EqCol(prev.RunID)).
		Where(prev.Finding.In(findingUnknown, findingReview), r.Target.Eq(run.Target), r.CompletedAt.Lte(now.Add(-inventoryInterval)))
	key := gen.Columns{i.StorageKey}
	objects := func(conds ...gen.Condition) field.Expr {
		return key.In(o.WithContext(ctx).Select(o.StorageKey).Where(conds...))
	}
	unknown := field.Not(objects())
	live := key.In(v.WithContext(ctx).Select(v.StorageKey))
	changedVideo := v.WithContext(ctx).Select(v.StorageKey).Where(v.StorageKey.EqCol(i.StorageKey), v.SizeBytes.NeqCol(i.SizeBytes))
	changedObject := objects(o.StorageKey.EqCol(i.StorageKey), o.SizeBytes.NeqCol(i.SizeBytes))
	openJobs := key.In(j.WithContext(ctx).Select(j.StorageKey).Where(j.State.Neq(models.VideoDeleteDone)))
	active := a.WithContext(ctx).Select(a.ID).Where(a.State.In(models.UploadPending, models.UploadVerifying))
	rules := []struct {
		finding string
		match   field.Expr
	}{
		{findingReview, field.And(unknown, key.In(prior))},
		{findingUnknown, unknown},
		{"size_changed", field.Or(changedObject, key.In(changedVideo))},
		{"live_conflict", field.And(objects(o.State.Neq(models.VideoObjectLive)), live)},
		{findingInspect, objects(o.State.Eq(models.VideoObjectInspect))},
		{findingLate, field.And(objects(o.State.Eq(models.VideoObjectDeleted), o.UpdatedAt.Lt(run.StartedAt)), key.In(j.WithContext(ctx).Select(j.StorageKey).Where(j.State.Eq(models.VideoDeleteDone))))},
		{"missing_job", field.And(objects(o.State.Eq(models.VideoObjectRetired)), field.Not(openJobs))},
		{"invalid_attempt", objects(o.State.Eq(models.VideoObjectReserved), field.Or(o.AttemptID.IsNull(), gen.Columns{o.AttemptID}.NotIn(active)))},
		{"unreferenced", field.And(objects(o.State.Eq(models.VideoObjectLive)), field.Not(live))},
	}
	for _, rule := range rules {
		if _, err := i.WithContext(ctx).Where(i.RunID.Eq(run.ID), i.Finding.IsNull(), rule.match).UpdateSimple(i.Finding.Value(rule.finding)); err != nil {
			return err
		}
	}
	if err := recordMissing(ctx, q, run); err != nil {
		return err
	}
	if _, err := i.WithContext(ctx).Where(i.RunID.Eq(run.ID), i.Finding.IsNull()).Delete(); err != nil {
		return err
	}
	var err error
	run.Anomalies, err = i.WithContext(ctx).Where(i.RunID.Eq(run.ID), i.Finding.NotIn(findingLate, findingInspect)).Count()
	if err != nil {
		return err
	}
	late, err := i.WithContext(ctx).Where(i.RunID.Eq(run.ID), i.Finding.Eq(findingLate)).Count()
	if err != nil {
		return err
	}
	if late > cleanupBatch {
		run.Anomalies += late
	}
	run.Stuck, err = j.WithContext(ctx).Where(field.Or(j.State.Eq(models.VideoDeleteQuarantined), field.And(j.State.Neq(models.VideoDeleteDone), j.DueAt.Lt(now.Add(-time.Hour))))).Count()
	return err
}

// Only clips published before the listing started can be missing from it.
func recordMissing(ctx context.Context, q *query.Query, run *generated.VideoInventoryRun) error {
	i, v := q.VideoInventoryItem, q.SetVideo
	listed := i.WithContext(ctx).Select(i.StorageKey).Where(i.RunID.Eq(run.ID))
	const batch = 500
	for {
		rows, err := v.WithContext(ctx).Distinct(v.StorageKey).Where(v.Status.Eq(models.VideoReady), v.CreatedAt.Lt(run.StartedAt), gen.Columns{v.StorageKey}.NotIn(listed)).Limit(batch).Find()
		if err != nil || len(rows) == 0 {
			return err
		}
		items := make([]*generated.VideoInventoryItem, 0, len(rows))
		for _, row := range rows {
			items = append(items, &generated.VideoInventoryItem{RunID: run.ID, StorageKey: row.StorageKey, Finding: ptr("missing")})
		}
		if err := i.WithContext(ctx).Create(items...); err != nil {
			return err
		}
		if len(rows) < batch {
			return nil
		}
	}
}

// Only reopen an existing tombstone. A listing alone never authorizes deletion.
func (w *cleanupWorker) requeueLate(ctx context.Context) error {
	return w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		q := query.Use(db)
		i, r, o, j := q.VideoInventoryItem, q.VideoInventoryRun, q.VideoObject, q.VideoDeleteJob
		late := i.WithContext(ctx).Select(i.StorageKey).Join(&generated.VideoInventoryRun{}, r.ID.EqCol(i.RunID)).
			Where(r.Target.Eq(w.cfg.Target), r.CompletedAt.IsNotNull(), r.Anomalies.Eq(0), r.StartedAt.Gte(w.started), r.StartedAt.GtCol(o.UpdatedAt), i.StorageKey.EqCol(j.StorageKey), i.Finding.Eq(findingLate))
		rows, err := j.WithContext(ctx).Select(j.StorageKey).Join(&generated.VideoObject{}, o.StorageKey.EqCol(j.StorageKey)).
			Where(j.State.Eq(models.VideoDeleteDone), o.State.Eq(models.VideoObjectDeleted), gen.Columns{j.StorageKey}.In(late)).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Limit(cleanupBatch).Find()
		if err != nil || len(rows) == 0 {
			return err
		}
		keys := make([]string, 0, len(rows))
		for _, row := range rows {
			keys = append(keys, row.StorageKey)
		}
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		if _, err := o.WithContext(ctx).Where(o.StorageKey.In(keys...)).UpdateSimple(o.State.Value(models.VideoObjectRetired)); err != nil {
			return err
		}
		_, err = j.WithContext(ctx).Where(j.StorageKey.In(keys...)).UpdateSimple(j.State.Value(models.VideoDeletePending), j.DueAt.Value(now), j.Attempts.Value(0))
		return err
	})
}

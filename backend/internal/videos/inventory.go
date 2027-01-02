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

func (worker *cleanupWorker) authorized(ctx context.Context) error {
	if worker.cfg.DryRun || worker.cfg.ApprovedRun == uuid.Nil || worker.cfg.Target == "" {
		return errInventory
	}
	now, err := databaseTime(worker.db.WithContext(ctx))
	if err != nil {
		return err
	}
	runs := query.Use(worker.db).VideoInventoryRun
	otherRuns := runs.As("other_runs")
	recentReport := otherRuns.WithContext(ctx).Where(
		otherRuns.Target.Eq(worker.cfg.Target),
		otherRuns.StartedAt.Gte(worker.started),
		otherRuns.CompletedAt.Gt(now.Add(-inventoryFreshness)),
	)
	blockingReport := otherRuns.WithContext(ctx).Where(otherRuns.StartedAt.GteCol(runs.StartedAt), field.Or(
		otherRuns.CompletedAt.IsNull(), otherRuns.Anomalies.Gt(0), otherRuns.Failure.IsNotNull(), otherRuns.Target.Neq(worker.cfg.Target)))
	count, err := runs.WithContext(ctx).Where(
		runs.ID.Eq(worker.cfg.ApprovedRun), runs.Target.Eq(worker.cfg.Target),
		runs.CompletedAt.IsNotNull(), gen.Exists(recentReport),
	).Not(gen.Exists(blockingReport)).Count()
	if err != nil {
		return err
	}
	if count != 1 {
		return errInventory
	}
	return nil
}

func (worker *cleanupWorker) claimPage(ctx context.Context) (*generated.VideoInventoryRun, error) {
	var claimed *generated.VideoInventoryRun
	err := worker.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		locked, err := tryTransactionLock(db, "fitlytics.video_inventory")
		if err != nil || !locked {
			return err
		}
		runs := query.Use(db).VideoInventoryRun
		run, err := runs.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Order(runs.StartedAt.Desc()).Take()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		if run != nil {
			if run.Target != worker.cfg.Target {
				return errInventory
			}
			if run.CompletedAt != nil && !run.StartedAt.Before(worker.started) && now.Before(run.CompletedAt.Add(inventoryInterval)) {
				return nil
			}
			if run.LeaseUntil != nil && now.Before(*run.LeaseUntil) {
				return nil
			}
		}
		if run == nil || run.CompletedAt != nil {
			run = &generated.VideoInventoryRun{ID: uuid.New(), Target: worker.cfg.Target, StartedAt: now}
			if err := runs.WithContext(ctx).Create(run); err != nil {
				return err
			}
		}
		run.Generation++
		_, err = runs.WithContext(ctx).Where(runs.ID.Eq(run.ID)).UpdateSimple(runs.Generation.Value(run.Generation), runs.LeaseUntil.Value(now.Add(cleanupLease)))
		claimed = run
		return err
	})
	return claimed, err
}

// Each cleanup poll advances at most one page of the shared inventory.
func (worker *cleanupWorker) inventory(ctx context.Context) error {
	run, err := worker.claimPage(ctx)
	if err != nil || run == nil {
		return err
	}
	listCtx, cancel := context.WithTimeout(ctx, storageTimeout)
	page, err := worker.store.List(listCtx, "", run.CursorToken)
	cancel()
	if err == nil && run.CursorToken != "" && page.Next == run.CursorToken {
		err = storage.ErrIncomplete
	}
	if err == nil {
		err = worker.savePage(ctx, run, page)
	}
	if err == nil {
		return nil
	}
	// A failed listing is never evidence of absence. Restart on page one.
	runs := query.Use(worker.db).VideoInventoryRun
	_, resetErr := runs.WithContext(ctx).Where(runs.ID.Eq(run.ID), runs.Generation.Eq(run.Generation), runs.CompletedAt.IsNull()).
		UpdateSimple(runs.Failure.Value(failureCode(err)), runs.CursorToken.Value(""), runs.Listed.Value(0), runs.LeaseUntil.Null())
	if resetErr != nil {
		return errors.Join(err, resetErr)
	}
	return err
}

func (worker *cleanupWorker) savePage(ctx context.Context, run *generated.VideoInventoryRun, page storage.InventoryPage) error {
	// All comparison queries must see the same ledger and live references.
	return worker.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		queries := query.Use(db)
		runs, inventoryItems := queries.VideoInventoryRun, queries.VideoInventoryItem
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		current, err := runs.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(runs.ID.Eq(run.ID), runs.Generation.Eq(run.Generation), runs.LeaseUntil.Gt(now)).Take()
		if err != nil {
			return err
		}
		if current.Failure != nil {
			if _, err := inventoryItems.WithContext(ctx).Where(inventoryItems.RunID.Eq(run.ID)).Delete(); err != nil {
				return err
			}
		}
		items := make([]*generated.VideoInventoryItem, 0, len(page.Objects))
		for _, item := range page.Objects {
			items = append(items, &generated.VideoInventoryItem{RunID: run.ID, StorageKey: item.Key, SizeBytes: &item.Size})
		}
		if len(items) > 0 {
			if err := inventoryItems.WithContext(ctx).Create(items...); err != nil {
				return err
			}
		}
		updates := []field.AssignExpr{
			runs.CursorToken.Value(page.Next), runs.Listed.Value(run.Listed + int64(len(items))),
			runs.LeaseUntil.Null(), runs.Failure.Null(),
		}
		if page.Next == "" {
			if err := compareInventory(ctx, queries, run, now); err != nil {
				return err
			}
			completed, err := databaseTime(db)
			if err != nil {
				return err
			}
			updates = append(updates, runs.CompletedAt.Value(completed), runs.Anomalies.Value(run.Anomalies), runs.Stuck.Value(run.Stuck))
			worker.log.Info("video inventory compared", "run", run.ID, "anomalies", run.Anomalies, "stuck", run.Stuck)
		}
		_, err = runs.WithContext(ctx).Where(runs.ID.Eq(run.ID)).UpdateSimple(updates...)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
}

// Apply the first matching finding to each key in the completed listing.
func compareInventory(ctx context.Context, queries *query.Query, run *generated.VideoInventoryRun, now time.Time) error {
	inventoryItems, runs := queries.VideoInventoryItem, queries.VideoInventoryRun
	ledger, videos := queries.VideoObject, queries.SetVideo
	jobs, attempts := queries.VideoDeleteJob, queries.VideoUploadAttempt
	previousItems := inventoryItems.As("previous")

	previouslyUnknownKeys := previousItems.WithContext(ctx).Select(previousItems.StorageKey).
		Join(&generated.VideoInventoryRun{}, runs.ID.EqCol(previousItems.RunID)).
		Where(previousItems.Finding.In(findingUnknown, findingReview), runs.Target.Eq(run.Target), runs.CompletedAt.Lte(now.Add(-inventoryInterval)))
	inventoryKey := gen.Columns{inventoryItems.StorageKey}
	inLedger := func(conditions ...gen.Condition) field.Expr {
		return inventoryKey.In(ledger.WithContext(ctx).Select(ledger.StorageKey).Where(conditions...))
	}
	untracked := field.Not(inLedger())
	hasLiveVideo := inventoryKey.In(videos.WithContext(ctx).Select(videos.StorageKey))
	resizedVideoKeys := videos.WithContext(ctx).Select(videos.StorageKey).
		Where(videos.StorageKey.EqCol(inventoryItems.StorageKey), videos.SizeBytes.NeqCol(inventoryItems.SizeBytes))
	ledgerSizeChanged := inLedger(ledger.StorageKey.EqCol(inventoryItems.StorageKey), ledger.SizeBytes.NeqCol(inventoryItems.SizeBytes))
	hasOpenJob := inventoryKey.In(jobs.WithContext(ctx).Select(jobs.StorageKey).Where(jobs.State.Neq(models.VideoDeleteDone)))
	activeAttemptIDs := attempts.WithContext(ctx).Select(attempts.ID).Where(attempts.State.In(models.UploadPending, models.UploadVerifying))
	hasCompletedJob := inventoryKey.In(jobs.WithContext(ctx).Select(jobs.StorageKey).Where(jobs.State.Eq(models.VideoDeleteDone)))
	deletedBeforeScan := inLedger(ledger.State.Eq(models.VideoObjectDeleted), ledger.UpdatedAt.Lt(run.StartedAt))
	missingActiveAttempt := field.Or(ledger.AttemptID.IsNull(), gen.Columns{ledger.AttemptID}.NotIn(activeAttemptIDs))
	rules := []struct {
		finding string
		match   field.Expr
	}{
		{findingReview, field.And(untracked, inventoryKey.In(previouslyUnknownKeys))},
		{findingUnknown, untracked},
		{"size_changed", field.Or(ledgerSizeChanged, inventoryKey.In(resizedVideoKeys))},
		{"live_conflict", field.And(inLedger(ledger.State.Neq(models.VideoObjectLive)), hasLiveVideo)},
		{findingInspect, inLedger(ledger.State.Eq(models.VideoObjectInspect))},
		{findingLate, field.And(deletedBeforeScan, hasCompletedJob)},
		{"missing_job", field.And(inLedger(ledger.State.Eq(models.VideoObjectRetired)), field.Not(hasOpenJob))},
		{"invalid_attempt", inLedger(ledger.State.Eq(models.VideoObjectReserved), missingActiveAttempt)},
		{"unreferenced", field.And(inLedger(ledger.State.Eq(models.VideoObjectLive)), field.Not(hasLiveVideo))},
	}
	for _, rule := range rules {
		_, err := inventoryItems.WithContext(ctx).
			Where(inventoryItems.RunID.Eq(run.ID), inventoryItems.Finding.IsNull(), rule.match).
			UpdateSimple(inventoryItems.Finding.Value(rule.finding))
		if err != nil {
			return err
		}
	}
	if err := recordMissing(ctx, queries, run); err != nil {
		return err
	}
	if _, err := inventoryItems.WithContext(ctx).Where(inventoryItems.RunID.Eq(run.ID), inventoryItems.Finding.IsNull()).Delete(); err != nil {
		return err
	}
	var err error
	run.Anomalies, err = inventoryItems.WithContext(ctx).Where(inventoryItems.RunID.Eq(run.ID), inventoryItems.Finding.NotIn(findingLate, findingInspect)).Count()
	if err != nil {
		return err
	}
	lateCount, err := inventoryItems.WithContext(ctx).Where(inventoryItems.RunID.Eq(run.ID), inventoryItems.Finding.Eq(findingLate)).Count()
	if err != nil {
		return err
	}
	if lateCount > cleanupBatch {
		run.Anomalies += lateCount
	}
	overdue := field.And(jobs.State.Neq(models.VideoDeleteDone), jobs.DueAt.Lt(now.Add(-time.Hour)))
	run.Stuck, err = jobs.WithContext(ctx).Where(field.Or(jobs.State.Eq(models.VideoDeleteQuarantined), overdue)).Count()
	return err
}

// Only clips published before the listing started can be missing from it.
func recordMissing(ctx context.Context, queries *query.Query, run *generated.VideoInventoryRun) error {
	inventoryItems, videos := queries.VideoInventoryItem, queries.SetVideo
	listedKeys := inventoryItems.WithContext(ctx).Select(inventoryItems.StorageKey).Where(inventoryItems.RunID.Eq(run.ID))
	const batchSize = 500
	for {
		rows, err := videos.WithContext(ctx).Distinct(videos.StorageKey).Where(
			videos.Status.Eq(models.VideoReady), videos.CreatedAt.Lt(run.StartedAt),
			gen.Columns{videos.StorageKey}.NotIn(listedKeys),
		).Limit(batchSize).Find()
		if err != nil || len(rows) == 0 {
			return err
		}
		items := make([]*generated.VideoInventoryItem, 0, len(rows))
		for _, row := range rows {
			items = append(items, &generated.VideoInventoryItem{RunID: run.ID, StorageKey: row.StorageKey, Finding: ptr("missing")})
		}
		if err := inventoryItems.WithContext(ctx).Create(items...); err != nil {
			return err
		}
		if len(rows) < batchSize {
			return nil
		}
	}
}

// Only reopen an existing tombstone. A listing alone never authorizes deletion.
func (worker *cleanupWorker) requeueLate(ctx context.Context) error {
	return worker.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		queries := query.Use(db)
		inventoryItems, runs := queries.VideoInventoryItem, queries.VideoInventoryRun
		ledger, jobs := queries.VideoObject, queries.VideoDeleteJob
		lateKeys := inventoryItems.WithContext(ctx).Select(inventoryItems.StorageKey).Join(&generated.VideoInventoryRun{}, runs.ID.EqCol(inventoryItems.RunID)).
			Where(
				runs.Target.Eq(worker.cfg.Target), runs.CompletedAt.IsNotNull(), runs.Anomalies.Eq(0),
				runs.StartedAt.Gte(worker.started), runs.StartedAt.GtCol(ledger.UpdatedAt),
				inventoryItems.StorageKey.EqCol(jobs.StorageKey), inventoryItems.Finding.Eq(findingLate),
			)
		completedJobs, err := jobs.WithContext(ctx).Select(jobs.StorageKey).Join(&generated.VideoObject{}, ledger.StorageKey.EqCol(jobs.StorageKey)).
			Where(jobs.State.Eq(models.VideoDeleteDone), ledger.State.Eq(models.VideoObjectDeleted), gen.Columns{jobs.StorageKey}.In(lateKeys)).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Limit(cleanupBatch).Find()
		if err != nil || len(completedJobs) == 0 {
			return err
		}
		keys := make([]string, 0, len(completedJobs))
		for _, row := range completedJobs {
			keys = append(keys, row.StorageKey)
		}
		now, err := databaseTime(db)
		if err != nil {
			return err
		}
		if _, err := ledger.WithContext(ctx).Where(ledger.StorageKey.In(keys...)).UpdateSimple(ledger.State.Value(models.VideoObjectRetired)); err != nil {
			return err
		}
		_, err = jobs.WithContext(ctx).Where(jobs.StorageKey.In(keys...)).
			UpdateSimple(jobs.State.Value(models.VideoDeletePending), jobs.DueAt.Value(now), jobs.Attempts.Value(0))
		return err
	})
}

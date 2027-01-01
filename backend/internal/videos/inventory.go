package videos

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

func (w *cleanupWorker) authorized(ctx context.Context) error {
	if w.cfg.DryRun || w.cfg.ApprovedRun == uuid.Nil || w.cfg.Target == "" {
		return errInventory
	}
	var ok bool
	err := w.db.WithContext(ctx).Raw(`
 select exists (
 select 1 from video_inventory_runs approved
 where approved.id=? and approved.target=? and approved.completed_at is not null
 and exists (select 1 from video_inventory_runs where target=approved.target and started_at>=? and completed_at > now()-interval '26 hours')
 and not exists (select 1 from video_inventory_runs r where r.started_at >= approved.started_at
 and (r.completed_at is null or r.anomalies>0 or r.failure is not null or r.target<>approved.target))
 )`, w.cfg.ApprovedRun, w.cfg.Target, w.started).Scan(&ok).Error
	if err != nil {
		return err
	}
	if !ok {
		return errInventory
	}
	return nil
}

// Claim one page at a time. Never keep the database transaction open across ListObjectsV2.
func (w *cleanupWorker) inventory(ctx context.Context) error {
	var run generated.VideoInventoryRun
	var claimed bool
	err := w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		var locked bool
		if err := db.Raw("select pg_try_advisory_xact_lock(hashtextextended('fitlytics.video_inventory',0))").Scan(&locked).Error; err != nil || !locked {
			return err
		}
		err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Order("started_at desc").Limit(1).Find(&run).Error
		if err != nil {
			return err
		}
		var now time.Time
		if err := db.Raw("select now()").Scan(&now).Error; err != nil {
			return err
		}
		if run.ID != uuid.Nil && run.Target != w.cfg.Target {
			return errInventory
		}
		if run.CompletedAt != nil && !run.StartedAt.Before(w.started) && now.Before(run.CompletedAt.Add(24*time.Hour)) {
			return nil
		}
		if run.ID == uuid.Nil || run.CompletedAt != nil {
			run = generated.VideoInventoryRun{ID: uuid.New(), Target: w.cfg.Target, StartedAt: now}
			if err := db.Create(&run).Error; err != nil {
				return err
			}
		}
		if run.LeaseUntil != nil && now.Before(*run.LeaseUntil) {
			return nil
		}
		claimed = true
		run.Generation++
		return db.Model(&run).Updates(map[string]any{"generation": run.Generation, "lease_until": now.Add(cleanupLease)}).Error
	})
	if err != nil || !claimed {
		return err
	}
	work, cancel := context.WithTimeout(ctx, storageTimeout)
	page, err := w.store.List(work, "", run.CursorToken)
	cancel()
	if err == nil && run.CursorToken != "" && page.Next == run.CursorToken {
		err = storage.ErrIncomplete
	}
	if err == nil {
		err = w.savePage(ctx, &run, page)
	}
	if err != nil {
		// A failed listing is never evidence of absence. Restart from page one on the next poll.
		w.db.WithContext(ctx).Model(&generated.VideoInventoryRun{}).Where("id=? and generation=? and completed_at is null", run.ID, run.Generation).
			Updates(map[string]any{"failure": failureCode(err), "cursor_token": "", "listed": 0, "lease_until": nil})
		return err
	}
	return nil
}

func (w *cleanupWorker) savePage(ctx context.Context, run *generated.VideoInventoryRun, page storage.InventoryPage) error {
	return w.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		var current generated.VideoInventoryRun
		if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? and generation=? and lease_until>now()", run.ID, run.Generation).Take(&current).Error; err != nil {
			return err
		}
		if current.Failure != nil {
			if err := db.Where("run_id=?", run.ID).Delete(&generated.VideoInventoryItem{}).Error; err != nil {
				return err
			}
		}
		items := make([]generated.VideoInventoryItem, 0, len(page.Objects))
		for _, item := range page.Objects {
			items = append(items, generated.VideoInventoryItem{RunID: run.ID, StorageKey: item.Key, SizeBytes: &item.Size})
		}
		if len(items) > 0 {
			if err := db.Create(&items).Error; err != nil {
				return err
			}
		}
		updates := map[string]any{"cursor_token": page.Next, "listed": run.Listed + int64(len(items)), "lease_until": nil, "failure": nil}
		if page.Next == "" {
			if err := w.compare(db, run); err != nil {
				return err
			}
			updates["completed_at"] = gorm.Expr("clock_timestamp()")
			updates["anomalies"] = run.Anomalies
			updates["stuck"] = run.Stuck
		}
		return db.Model(&current).Updates(updates).Error
	})
}

// Compare a complete listing in sets. Objects published after scanning began
// may be absent from an earlier page, so defer missing-file reports for them.
func (w *cleanupWorker) compare(db *gorm.DB, run *generated.VideoInventoryRun) error {
	err := db.Exec(`
 with findings as (
 select i.storage_key, case
 when o.storage_key is null and exists (
   select 1 from video_inventory_items prev join video_inventory_runs r on r.id=prev.run_id
   where prev.storage_key=i.storage_key and prev.finding in ('unknown','manual_review')
     and r.target=? and r.completed_at<=now()-interval '1 day'
 ) then 'manual_review'
 when o.storage_key is null then 'unknown'
 when o.size_bytes<>i.size_bytes or exists(select 1 from set_videos v where v.storage_key=i.storage_key and v.deleted_at is null and v.size_bytes<>i.size_bytes) then 'size_changed'
 when o.state<>'live' and exists(select 1 from set_videos v where v.storage_key=i.storage_key and v.deleted_at is null) then 'live_conflict'
 when o.state='inspect' then 'inspect'
 when o.state='deleted' and j.state='done' and o.updated_at<? then 'late'
 when o.state='retired' and (j.state is null or j.state='done') then 'missing_job'
 when o.state='reserved' and (a.state is null or a.state not in ('pending','verifying')) then 'invalid_attempt'
 when o.state='live' and not exists(select 1 from set_videos v where v.storage_key=o.storage_key and v.deleted_at is null) then 'unreferenced'
 end as finding
 from video_inventory_items i left join video_objects o using(storage_key)
 left join video_upload_attempts a on a.id=o.attempt_id
 left join video_delete_jobs j on j.storage_key=i.storage_key
 where i.run_id=?)
 update video_inventory_items i set finding=f.finding from findings f
 where i.run_id=? and i.storage_key=f.storage_key and f.finding is not null`, run.Target, run.StartedAt, run.ID, run.ID).Error
	if err != nil {
		return err
	}
	if err := db.Exec(`
 insert into video_inventory_items(run_id,storage_key,finding)
 select distinct ?::uuid,v.storage_key,'missing' from set_videos v
 where v.deleted_at is null and v.status='ready' and v.created_at < ?
 on conflict(run_id,storage_key) do nothing`, run.ID, run.StartedAt).Error; err != nil {
		return err
	}
	if err := db.Where("run_id=? and finding is null", run.ID).Delete(&generated.VideoInventoryItem{}).Error; err != nil {
		return err
	}
	if err := db.Raw(`select count(*) filter (where finding not in ('late','inspect')) +
 case when count(*) filter (where finding='late') > ? then count(*) filter (where finding='late') else 0 end
 from video_inventory_items where run_id=?`, cleanupBatch, run.ID).Scan(&run.Anomalies).Error; err != nil {
		return err
	}
	if err := db.Model(&generated.VideoDeleteJob{}).Where("state='quarantined' or (state <> 'done' and due_at < now()-interval '1 hour')").Count(&run.Stuck).Error; err != nil {
		return err
	}
	w.log.Info("video inventory compared", "run", run.ID, "anomalies", run.Anomalies, "stuck", run.Stuck)
	return nil
}

// Only reopen an existing tombstone. A listing alone never authorizes deletion.
func (w *cleanupWorker) requeueLate(ctx context.Context) error {
	return w.db.WithContext(ctx).Exec(`
 with late as (
 select o.storage_key from video_objects o join video_delete_jobs j using(storage_key)
 join video_inventory_items i using(storage_key) join video_inventory_runs r on r.id=i.run_id
 where r.target=? and r.completed_at is not null and r.anomalies=0 and r.started_at>=? and r.started_at>o.updated_at and i.finding='late'
 and o.state='deleted' and j.state='done'
 limit 25 for update of j,o skip locked
 ), reopened as (
 update video_objects set state='retired',updated_at=now() where storage_key in (select storage_key from late)
 returning storage_key)
 update video_delete_jobs set state='pending',due_at=now(),attempts=0
 where storage_key in (select storage_key from reopened)`, w.cfg.Target, w.started).Error
}

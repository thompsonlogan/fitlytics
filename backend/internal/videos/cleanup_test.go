package videos

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/config"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
)

type inventoryStore struct {
	mu                 sync.Mutex
	page               storage.InventoryPage
	listErr, deleteErr error
	deleted            []string
	cursor             string
}

func (s *inventoryStore) List(ctx context.Context, prefix, cursor string) (storage.InventoryPage, error) {
	s.cursor = cursor
	return s.page, s.listErr
}
func (s *inventoryStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, key)
	return s.deleteErr
}
func cleanupFixture(t *testing.T) (*uploadFixture, *cleanupWorker, *inventoryStore) {
	f := newUploadFixture(t)
	store := &inventoryStore{}
	w := &cleanupWorker{db: f.db, store: store, cfg: config.VideoCleanup{DryRun: true, Target: "test|local|private", Concurrency: 2}, log: silentLogger()}
	requireOK(t, w.tick(t.Context()))
	var run generated.VideoInventoryRun
	requireOK(t, f.db.First(&run).Error)
	w.cfg.ApprovedRun = run.ID
	w.cfg.DryRun = false
	requireOK(t, w.authorized(t.Context()))
	return f, w, store
}
func dueJob(t *testing.T, w *cleanupWorker) *generated.VideoDeleteJob {
	t.Helper()
	job, err := w.claim(t.Context())
	requireOK(t, err)
	if job == nil {
		t.Fatal("no due job")
	}
	return job
}

func TestCleanupCrashAndLeaseRecovery(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.publish(t, 0)
	requireOK(t, f.svc.Delete(ctx, id, f.owner))
	first := dueJob(t, w)
	requireOK(t, w.check(ctx, first))
	requireOK(t, store.Delete(ctx, first.StorageKey))
	if j, err := w.claim(ctx); j != nil || err != nil {
		t.Fatal("double claim", j, err)
	}
	requireOK(t, f.db.Model(first).Update("lease_until", time.Now().Add(-time.Minute)).Error)
	next := dueJob(t, w)
	if next.Generation <= first.Generation {
		t.Fatal("lease was reused")
	}
	if !errors.Is(w.ack(ctx, first, nil), errConflict) {
		t.Fatal("stale ack")
	}
	store.deleteErr = storage.ErrNotFound
	requireOK(t, w.process(ctx, next))
	if !errors.Is(w.ack(ctx, next, nil), errConflict) {
		t.Fatal("double ack")
	}
	var o generated.VideoObject
	requireOK(t, f.db.Where("storage_key=?", next.StorageKey).First(&o).Error)
	if o.State != models.VideoObjectDeleted {
		t.Fatal(o.State)
	}
}

func TestSweepAndLateArrival(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.reserve(t, 0)
	past := time.Now().Add(-time.Hour)
	requireOK(t, f.db.Model(&generated.VideoUploadAttempt{ID: id}).Updates(map[string]any{"created_at": past, "grant_expires_at": past, "finalize_by": past}).Error)
	w.cfg.DryRun = true
	requireOK(t, w.tick(ctx))
	var attempt generated.VideoUploadAttempt
	requireOK(t, f.db.First(&attempt, id).Error)
	if attempt.State != models.UploadPending {
		t.Fatal("dry run changed attempt")
	}
	w.cfg.DryRun = false
	requireOK(t, w.tick(ctx))
	requireOK(t, f.db.First(&attempt, id).Error)
	if attempt.State != models.UploadExpired || attempt.Note != nil || attempt.OriginalName != nil || len(store.deleted) > 0 {
		t.Fatal("unsafe sweep")
	}
	f.reserve(t, 1)
	key := attempt.StagingKey
	requireOK(t, f.db.Model(&generated.VideoObject{}).Where("storage_key=?", key).Update("delete_after", past).Error)
	requireOK(t, f.db.Model(&generated.VideoDeleteJob{}).Where("storage_key=?", key).Update("due_at", past).Error)
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 1 {
		t.Fatal("eligible staging not removed")
	}
	store.page.Objects = []storage.InventoryObject{{Key: key, Size: 123}}
	ageInventory(t, w)
	requireOK(t, w.tick(ctx))
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 2 || store.deleted[1] != key {
		t.Fatal("late PUT not cleaned exactly once", store.deleted)
	}
}

func TestSweepStaleCopy(t *testing.T) {
	f, w, _ := cleanupFixture(t)
	ctx := t.Context()
	id := f.reserve(t, 0)
	a, _, err := f.repo.Claim(ctx, id, f.owner)
	requireOK(t, err)
	key := "videos/" + id.String() + "/" + uuid.NewString() + ".mp4"
	requireOK(t, f.repo.PrepareCopy(ctx, a, key))
	requireOK(t, w.sweep(ctx))
	if _, _, err := f.repo.Claim(ctx, id, f.owner); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	requireOK(t, f.db.Model(&generated.VideoUploadAttempt{ID: id}).Update("lease_until", time.Now().Add(-time.Minute)).Error)
	requireOK(t, w.sweep(ctx))
	if _, err := f.repo.Finish(ctx, a, key, nil, testLimits()); !errors.Is(err, errConflict) {
		t.Fatal("stale copy", err)
	}
	_, err = f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
	var job generated.VideoDeleteJob
	requireOK(t, f.db.Where("storage_key=?", key).First(&job).Error)
	if !job.DueAt.After(time.Now()) {
		t.Fatal("lost write grace")
	}
}

func TestCleanupCascade(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.publish(t, 0)
	f.publish(t, 1)
	link := &generated.CoachAthlete{ID: uuid.New(), CoachUserID: f.owner, AthleteUserID: f.owner}
	requireOK(t, f.db.Create(link).Error)
	note := &generated.CoachNote{ID: uuid.New(), AuthorUserID: f.owner, CoachAthleteID: link.ID, SetVideoID: &id, Body: "keep"}
	requireOK(t, f.db.Create(note).Error)
	requireOK(t, f.db.Unscoped().Delete(&generated.SetLog{ID: f.sets[0]}).Error)
	var saved generated.CoachNote
	requireOK(t, f.db.First(&saved, note.ID).Error)
	if saved.SetVideoID != nil {
		t.Fatal("coach note still linked")
	}
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 1 {
		t.Fatal("parent cascade", store.deleted)
	}
	requireOK(t, f.db.Unscoped().Delete(&generated.User{ID: f.owner}).Error)
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 2 {
		t.Fatal("user cascade", store.deleted)
	}
}

func TestCleanupProtectsLiveAndQuarantinesFailures(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.publish(t, 0)
	var row generated.SetVideo
	requireOK(t, f.db.First(&row, id).Error)
	requireOK(t, f.svc.Delete(ctx, id, f.owner))
	requireOK(t, f.db.Unscoped().Model(&row).Update("deleted_at", nil).Error)
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 0 {
		t.Fatal("removed referenced object")
	}
	other := f.publish(t, 1)
	requireOK(t, f.svc.Delete(ctx, other, f.owner))
	for i := 1; i <= 8; i++ {
		store.deleteErr = errors.New("offline")
		if i == 1 {
			store.deleteErr = storage.ErrPermission
		}
		job := dueJob(t, w)
		requireOK(t, w.process(ctx, job))
		var saved generated.VideoDeleteJob
		requireOK(t, f.db.Where("storage_key=?", job.StorageKey).First(&saved).Error)
		if int(saved.Attempts) != i || !saved.DueAt.After(time.Now()) || (i == 1 && *saved.LastFailure != "permission") {
			t.Fatal(saved)
		}
		if i == 8 && saved.State != models.VideoDeleteQuarantined {
			t.Fatal(saved)
		}
		requireOK(t, f.db.Model(&saved).Update("due_at", time.Now().Add(-time.Minute)).Error)
	}
	if j, err := w.claim(ctx); j != nil || err != nil {
		t.Fatal("quarantine", j, err)
	}
}

func ageInventory(t *testing.T, w *cleanupWorker) {
	t.Helper()
	requireOK(t, w.db.Exec("update video_inventory_runs set started_at=started_at-interval '25 hours',completed_at=completed_at-interval '25 hours'").Error)
}

func TestInventoryRequiresCompleteMatchingReports(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	f.publish(t, 0)
	changed := f.publish(t, 1)
	var row generated.SetVideo
	requireOK(t, f.db.First(&row, changed).Error)
	w.cfg.Target = "restored|other|bucket"
	if !errors.Is(w.tick(ctx), errInventory) {
		t.Fatal("environment mismatch")
	}
	w.cfg.Target = "test|local|private"
	ageInventory(t, w)
	store.listErr = storage.ErrIncomplete
	if !errors.Is(w.inventory(ctx), storage.ErrIncomplete) || !errors.Is(w.authorized(ctx), errInventory) {
		t.Fatal("partial listing accepted")
	}
	store.listErr = nil
	store.page = storage.InventoryPage{Objects: []storage.InventoryObject{{Key: "videos/unknown", Size: 12}}, Next: "next"}
	requireOK(t, w.inventory(ctx))
	if !errors.Is(w.authorized(ctx), errInventory) {
		t.Fatal("checkpoint accepted")
	}
	store.page = storage.InventoryPage{Objects: []storage.InventoryObject{{Key: row.StorageKey, Size: 12}}}
	requireOK(t, w.inventory(ctx))
	if store.cursor != "next" || !errors.Is(w.authorized(ctx), errInventory) {
		t.Fatal("unsafe inventory")
	}
	var findings []generated.VideoInventoryItem
	requireOK(t, f.db.Order("finding").Find(&findings).Error)
	if len(findings) != 3 || *findings[0].Finding != "missing" || *findings[1].Finding != "size_changed" || *findings[2].Finding != "unknown" {
		t.Fatal("missing findings", findings)
	}
	ageInventory(t, w)
	store.page.Objects = append(store.page.Objects, storage.InventoryObject{Key: "videos/unknown", Size: 12})
	requireOK(t, w.inventory(ctx))
	var review generated.VideoInventoryItem
	requireOK(t, f.db.Where("finding='manual_review'").First(&review).Error)
	if len(store.deleted) != 0 {
		t.Fatal("orphan deleted")
	}
	requireOK(t, f.db.First(&row, changed).Error)
}

func TestCleanupRestartChecksRestoredDatabase(t *testing.T) {
	f, w, store := cleanupFixture(t)
	id := f.publish(t, 0)
	requireOK(t, f.svc.Delete(t.Context(), id, f.owner))
	f.publish(t, 1)
	restarted := *w
	restarted.started = time.Time{}
	if !errors.Is(restarted.tick(t.Context()), errInventory) || len(store.deleted) > 0 {
		t.Fatal("trusted pre-restore report despite missing published clip")
	}
}

func TestTriggerPreservesDeadlineAndIdentity(t *testing.T) {
	f, w, store := cleanupFixture(t)
	id := f.publish(t, 0)
	var row generated.SetVideo
	requireOK(t, f.db.First(&row, id).Error)
	later := time.Now().Add(time.Hour)
	requireOK(t, f.db.Model(&generated.VideoObject{}).Where("storage_key=?", row.StorageKey).Update("delete_after", later).Error)
	requireOK(t, f.svc.Delete(t.Context(), id, f.owner))
	requireOK(t, f.db.Unscoped().Delete(&row).Error)
	requireOK(t, w.tick(t.Context()))
	var job generated.VideoDeleteJob
	requireOK(t, f.db.Where("storage_key=?", row.StorageKey).First(&job).Error)
	if job.DueAt.Before(later.Add(-time.Millisecond)) || len(store.deleted) > 0 {
		t.Fatal("early deletion")
	}
	owner := uuid.New()
	legacy := generated.VideoObject{Kind: models.VideoKindLegacy, StorageKey: "users/" + owner.String() + "/set-videos/" + uuid.NewString() + ".mp4"}
	if recognized(&legacy, nil) {
		t.Fatal("unverified legacy")
	}
	legacy.LegacyOwnerID = &owner
	if !recognized(&legacy, nil) {
		t.Fatal("verified legacy rejected")
	}
	legacy.StorageKey += "/other"
	if recognized(&legacy, nil) {
		t.Fatal("invalid suffix")
	}
}

type blockingInventory struct {
	*inventoryStore
	started chan struct{}
}

func (s *blockingInventory) List(ctx context.Context, prefix, cursor string) (storage.InventoryPage, error) {
	close(s.started)
	<-ctx.Done()
	return storage.InventoryPage{}, ctx.Err()
}

func TestCleanupShutdown(t *testing.T) {
	f := newUploadFixture(t)
	pool, err := f.db.DB()
	requireOK(t, err)
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &blockingInventory{&inventoryStore{}, make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunCleanup(ctx, f.db, store, config.VideoCleanup{Enabled: true, DryRun: true, Target: "test", Interval: time.Minute}, silentLogger())
	}()
	select {
	case <-store.started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	if pool.Stats().InUse != 0 {
		t.Fatal("database connection held across R2 call")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestVideoRemovalQueuePaths(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "application"
		if direct {
			name = "direct soft delete"
		}
		t.Run(name, func(t *testing.T) {
			f := newUploadFixture(t)
			ctx := t.Context()
			id := f.publish(t, 0)
			q := query.Use(f.db)
			v, o, j := q.SetVideo, q.VideoObject, q.VideoDeleteJob
			row, err := v.WithContext(ctx).Where(v.ID.Eq(id)).Take()
			requireOK(t, err)
			if direct {
				_, err = v.WithContext(ctx).Where(v.ID.Eq(id)).Delete()
				requireOK(t, err)
			} else {
				// The application must enqueue even when the database fallback is absent.
				requireOK(t, f.db.Exec("alter table set_videos disable trigger queue_video_soft_delete").Error)
				requireOK(t, f.svc.Delete(ctx, id, f.owner))
			}
			_, err = o.WithContext(ctx).Where(o.StorageKey.Eq(row.StorageKey), o.State.Eq(models.VideoObjectRetired)).Take()
			requireOK(t, err)
			_, err = j.WithContext(ctx).Where(j.StorageKey.Eq(row.StorageKey), j.State.Eq(models.VideoDeletePending)).Take()
			requireOK(t, err)
		})
	}
}

func TestRecognizedVideoFormats(t *testing.T) {
	id := uuid.New()
	obj := generated.VideoObject{Kind: models.VideoKindPermanent, AttemptID: &id}
	attempt := generated.VideoUploadAttempt{ID: id}
	for mime, ext := range allowedContentTypes {
		attempt.ContentType = mime
		obj.StorageKey = storage.PermanentPrefix + id.String() + "/" + uuid.NewString() + "." + ext
		if !recognized(&obj, &attempt) {
			t.Fatalf("rejected %s", mime)
		}
		obj.StorageKey += ".extra"
		if recognized(&obj, &attempt) {
			t.Fatal("accepted invalid extension")
		}
	}
}

func TestInventoryMatchingAndRetiredKeys(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	live, removed := f.publish(t, 0), f.publish(t, 1)
	requireOK(t, f.svc.Delete(ctx, removed, f.owner))
	q := query.Use(f.db)
	o := q.VideoObject
	objects, err := o.WithContext(ctx).Where(o.Kind.Eq(models.VideoKindPermanent)).Find()
	requireOK(t, err)
	var retired string
	for _, obj := range objects {
		store.page.Objects = append(store.page.Objects, storage.InventoryObject{Key: obj.StorageKey, Size: *obj.SizeBytes})
		if *obj.AttemptID == removed {
			retired = obj.StorageKey
		}
	}
	ageInventory(t, w)
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 1 || store.deleted[0] != retired {
		t.Fatal("wrong deletion", store.deleted)
	}
	v := q.SetVideo
	_, err = v.WithContext(ctx).Where(v.ID.Eq(live)).Take()
	requireOK(t, err)
}

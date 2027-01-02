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
	run, err := query.Use(f.db).VideoInventoryRun.WithContext(t.Context()).Take()
	requireOK(t, err)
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
	queries := query.Use(f.db)
	jobs := queries.VideoDeleteJob
	_, err := jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(first.StorageKey)).UpdateSimple(jobs.LeaseUntil.Value(time.Now().Add(-time.Minute)))
	requireOK(t, err)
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
	objects := queries.VideoObject
	_, err = objects.WithContext(ctx).Where(objects.StorageKey.Eq(next.StorageKey), objects.State.Eq(models.VideoObjectDeleted)).Take()
	requireOK(t, err)
}

func TestSweepAndLateArrival(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.reserve(t, 0)
	past := time.Now().Add(-time.Hour)
	queries := query.Use(f.db)
	attempts := queries.VideoUploadAttempt
	_, err := attempts.WithContext(ctx).Where(attempts.ID.Eq(id)).UpdateSimple(
		attempts.CreatedAt.Value(past), attempts.GrantExpiresAt.Value(past), attempts.FinalizeBy.Value(past))
	requireOK(t, err)
	w.cfg.DryRun = true
	requireOK(t, w.tick(ctx))
	attempt, err := attempts.WithContext(ctx).Where(attempts.ID.Eq(id)).Take()
	requireOK(t, err)
	if attempt.State != models.UploadPending {
		t.Fatal("dry run changed attempt")
	}
	w.cfg.DryRun = false
	requireOK(t, w.tick(ctx))
	attempt, err = attempts.WithContext(ctx).Where(attempts.ID.Eq(id)).Take()
	requireOK(t, err)
	if attempt.State != models.UploadExpired || attempt.Note != nil || attempt.OriginalName != nil || len(store.deleted) > 0 {
		t.Fatal("unsafe sweep")
	}
	f.reserve(t, 1)
	key := attempt.StagingKey
	objects, jobs := queries.VideoObject, queries.VideoDeleteJob
	_, err = objects.WithContext(ctx).Where(objects.StorageKey.Eq(key)).UpdateSimple(objects.DeleteAfter.Value(past))
	requireOK(t, err)
	_, err = jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(key)).UpdateSimple(jobs.DueAt.Value(past))
	requireOK(t, err)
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
	attempts := query.Use(f.db).VideoUploadAttempt
	_, err = attempts.WithContext(ctx).Where(attempts.ID.Eq(id)).UpdateSimple(attempts.LeaseUntil.Value(time.Now().Add(-time.Minute)))
	requireOK(t, err)
	requireOK(t, w.sweep(ctx))
	_, err = attempts.WithContext(ctx).Where(attempts.ID.Eq(id), attempts.State.Eq(models.UploadPending), attempts.LeaseUntil.IsNull()).Take()
	requireOK(t, err)
	_, err = f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
	jobs := query.Use(f.db).VideoDeleteJob
	job, err := jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(key)).Take()
	requireOK(t, err)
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
	queries := query.Use(f.db)
	requireOK(t, queries.CoachAthlete.WithContext(ctx).Create(link))
	note := &generated.CoachNote{ID: uuid.New(), AuthorUserID: f.owner, CoachAthleteID: link.ID, SetVideoID: &id, Body: "keep"}
	requireOK(t, queries.CoachNote.WithContext(ctx).Create(note))
	sets := queries.SetLog
	_, err := sets.WithContext(ctx).Unscoped().Where(sets.ID.Eq(f.sets[0])).Delete()
	requireOK(t, err)
	notes := queries.CoachNote
	saved, err := notes.WithContext(ctx).Where(notes.ID.Eq(note.ID)).Take()
	requireOK(t, err)
	if saved.SetVideoID != nil {
		t.Fatal("coach note still linked")
	}
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 1 {
		t.Fatal("parent cascade", store.deleted)
	}
	users := queries.User
	_, err = users.WithContext(ctx).Unscoped().Where(users.ID.Eq(f.owner)).Delete()
	requireOK(t, err)
	requireOK(t, w.tick(ctx))
	if len(store.deleted) != 2 {
		t.Fatal("user cascade", store.deleted)
	}
}

func TestCleanupProtectsLiveAndQuarantinesFailures(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	id := f.publish(t, 0)
	queries := query.Use(f.db)
	videos, jobs := queries.SetVideo, queries.VideoDeleteJob
	requireOK(t, f.svc.Delete(ctx, id, f.owner))
	_, err := videos.WithContext(ctx).Unscoped().Where(videos.ID.Eq(id)).UpdateSimple(videos.DeletedAt.Null())
	requireOK(t, err)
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
		saved, err := jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(job.StorageKey)).Take()
		requireOK(t, err)
		if int(saved.Attempts) != i || !saved.DueAt.After(time.Now()) || (i == 1 && *saved.LastFailure != "permission") {
			t.Fatal(saved)
		}
		if i == 8 && saved.State != models.VideoDeleteQuarantined {
			t.Fatal(saved)
		}
		_, err = jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(job.StorageKey)).UpdateSimple(jobs.DueAt.Value(time.Now().Add(-time.Minute)))
		requireOK(t, err)
	}
	if j, err := w.claim(ctx); j != nil || err != nil {
		t.Fatal("quarantine", j, err)
	}
}

func ageInventory(t *testing.T, w *cleanupWorker) {
	t.Helper()
	runs := query.Use(w.db).VideoInventoryRun
	ctx := t.Context()
	latest, err := runs.WithContext(ctx).Order(runs.StartedAt.Desc()).Take()
	requireOK(t, err)
	_, err = runs.WithContext(ctx).Where(runs.ID.Eq(latest.ID)).UpdateSimple(
		runs.StartedAt.Value(latest.StartedAt.Add(-25*time.Hour)),
		runs.CompletedAt.Value(latest.CompletedAt.Add(-25*time.Hour)))
	requireOK(t, err)
}

func TestInventoryRequiresCompleteMatchingReports(t *testing.T) {
	f, w, store := cleanupFixture(t)
	ctx := t.Context()
	f.publish(t, 0)
	changed := f.publish(t, 1)
	queries := query.Use(f.db)
	videos, items := queries.SetVideo, queries.VideoInventoryItem
	row, err := videos.WithContext(ctx).Where(videos.ID.Eq(changed)).Take()
	requireOK(t, err)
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
	findings, err := items.WithContext(ctx).Order(items.Finding).Find()
	requireOK(t, err)
	if len(findings) != 3 || *findings[0].Finding != "missing" || *findings[1].Finding != "size_changed" || *findings[2].Finding != "unknown" {
		t.Fatal("missing findings", findings)
	}
	ageInventory(t, w)
	store.page.Objects = append(store.page.Objects, storage.InventoryObject{Key: "videos/unknown", Size: 12})
	requireOK(t, w.inventory(ctx))
	_, err = items.WithContext(ctx).Where(items.Finding.Eq(findingReview)).Take()
	requireOK(t, err)
	if len(store.deleted) != 0 {
		t.Fatal("orphan deleted")
	}
	_, err = videos.WithContext(ctx).Where(videos.ID.Eq(changed)).Take()
	requireOK(t, err)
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
	for _, path := range []string{"application", "direct soft delete"} {
		t.Run(path, func(t *testing.T) {
			fixture := newUploadFixture(t)
			ctx := t.Context()
			id := fixture.publish(t, 0)
			queries := query.Use(fixture.db)
			videos, objects, jobs := queries.SetVideo, queries.VideoObject, queries.VideoDeleteJob
			row, err := videos.WithContext(ctx).Where(videos.ID.Eq(id)).Take()
			requireOK(t, err)
			deadline := time.Now().Add(time.Hour).Truncate(time.Microsecond)
			_, err = objects.WithContext(ctx).Where(objects.StorageKey.Eq(row.StorageKey)).UpdateSimple(objects.DeleteAfter.Value(deadline))
			requireOK(t, err)
			if path == "application" {
				// Trigger DDL is outside GORM Gen. Prove the app queues independently.
				requireOK(t, fixture.db.Exec("alter table set_videos disable trigger queue_video_soft_delete").Error)
				requireOK(t, fixture.svc.Delete(ctx, id, fixture.owner))
			} else {
				_, err = videos.WithContext(ctx).Where(videos.ID.Eq(id)).Delete()
				requireOK(t, err)
			}
			_, err = objects.WithContext(ctx).Where(objects.StorageKey.Eq(row.StorageKey), objects.State.Eq(models.VideoObjectRetired)).Take()
			requireOK(t, err)
			pending := func() {
				t.Helper()
				_, err := jobs.WithContext(ctx).Where(jobs.StorageKey.Eq(row.StorageKey), jobs.State.Eq(models.VideoDeletePending), jobs.DueAt.Gte(deadline)).Take()
				requireOK(t, err)
			}
			pending()
			_, err = videos.WithContext(ctx).Unscoped().Where(videos.ID.Eq(id)).Delete()
			requireOK(t, err)
			pending()
		})
	}
}

func TestRecognizedVideoFormats(t *testing.T) {
	id := uuid.New()
	obj := generated.VideoObject{Kind: models.VideoKindPermanent, AttemptID: &id}
	attempt := generated.VideoUploadAttempt{ID: id}
	obj.StorageKey = storage.PermanentPrefix + id.String() + "/" + uuid.NewString() + ".mp4"
	if recognized(&obj, nil) {
		t.Fatal("trusted a key without an upload attempt")
	}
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

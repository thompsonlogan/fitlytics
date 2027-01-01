package videos

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/smithy-go"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/storage"
	"github.com/thompsonlogan/fitlytics/backend/internal/testdb"
)

type uploadFixture struct {
	db             *gorm.DB
	owner, session uuid.UUID
	sets           []uuid.UUID
	store          *fakeStore
	repo           Repository
	svc            Service
}

func newUploadFixture(t *testing.T) *uploadFixture {
	return seedUploads(t, testdb.New(t))
}

func seedUploads(t *testing.T, db *gorm.DB) *uploadFixture {
	owner, exercise, session, entry := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	for _, row := range []any{
		&generated.User{ID: owner, WorkosUserID: owner.String(), DisplayName: "Test", UnitPreference: "metric", Timezone: "UTC"},
		&generated.Exercise{ID: exercise, Name: "Squat", CreatedByUserID: &owner, PrimaryMuscles: []string{"quads"}},
		&generated.Session{ID: session, UserID: owner, State: models.SessionInProgress, StartedAt: &now},
		&generated.SessionExercise{ID: entry, SessionID: session, Sequence: 1, ExerciseID: exercise, ExerciseNameSnapshot: "Squat"},
	} {
		if err := db.Omit("CanonicalRefFlag").Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	f := &uploadFixture{db: db, owner: owner, session: session, repo: NewRepository(db)}
	for i := 1; i <= 6; i++ {
		id := uuid.New()
		requireOK(t, db.Create(&generated.SetLog{ID: id, SessionExerciseID: entry, UserID: owner, ExerciseID: exercise, Sequence: int32(i), SetType: "working", State: models.SetLogPending}).Error)
		f.sets = append(f.sets, id)
	}
	f.store = &fakeStore{headFn: func(context.Context, string) (storage.HeadResult, error) {
		return storage.HeadResult{SizeBytes: 123, ContentType: "video/mp4", ETag: "abc"}, nil
	}, copyFn: func(source, key, etag string) error {
		if !strings.HasPrefix(source, "staging/") || !strings.HasPrefix(key, "videos/") || etag != "abc" {
			return errors.New("invalid copy")
		}
		return nil
	}}
	f.svc = NewService(f.repo, f.store, testLimits(), silentLogger())
	return f
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func uploadRequest() CreateVideoUploadRequest {
	return CreateVideoUploadRequest{Filename: "test.mp4", SizeBytes: 123, ContentType: "video/mp4", RequestID: ptr(uuid.New()), Note: ptr("test note")}
}

func TestDisconnectDuringCopy(t *testing.T) {
	f := newUploadFixture(t)
	id := f.reserve(t, 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.store.copyFn = func(string, string, string) error { cancel(); return nil }
	_, err := f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
	f.store.headFn = nil
	_, err = f.svc.Finalize(t.Context(), id, f.owner)
	requireOK(t, err)
}

type interruptedCopyRepo struct{ Repository }

func (interruptedCopyRepo) PrepareCopy(context.Context, *generated.VideoUploadAttempt, string) error {
	return errors.New("connection reset")
}

func TestFinalizeTransientFailures(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	id := f.reserve(t, 0)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	denied := &smithy.GenericAPIError{Code: "AccessDenied", Message: "https://private/file.mp4?signature=secret"}
	head, copyFn := f.store.headFn, f.store.copyFn
	for _, step := range []string{"head", "prepare", "copy"} {
		var repo Repository = f.repo
		f.store.headFn, f.store.copyFn = head, copyFn
		want := denied.Code
		switch step {
		case "head":
			f.store.headFn = func(context.Context, string) (storage.HeadResult, error) { return storage.HeadResult{}, denied }
		case "prepare":
			repo = interruptedCopyRepo{f.repo}
			want = "connection reset"
		case "copy":
			f.store.copyFn = func(string, string, string) error { return denied }
		}
		logs.Reset()
		_, err := NewService(repo, f.store, testLimits(), logger).Finalize(ctx, id, f.owner)
		if !errors.Is(err, errRetry) || !strings.Contains(logs.String(), want) || !strings.Contains(logs.String(), id.String()) || strings.Contains(logs.String(), "file.mp4") {
			t.Errorf("%s: err=%v logs=%q", step, err, logs.String())
		}
	}
	f.store.copyFn = copyFn
	_, err := f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
}

func (f *uploadFixture) reserve(t *testing.T, index int) uuid.UUID {
	t.Helper()
	res, err := f.svc.CreateUpload(t.Context(), f.session, f.sets[index], f.owner, uploadRequest())
	requireOK(t, err)
	if res.Video.Status != models.VideoPending || res.Video.PlaybackURL != nil || !strings.Contains(res.Upload.URL, "/staging/") {
		t.Fatal("unexpected reservation")
	}
	return res.Video.ID
}

func (f *uploadFixture) publish(t *testing.T, index int) uuid.UUID {
	t.Helper()
	id := f.reserve(t, index)
	row, err := f.svc.Finalize(t.Context(), id, f.owner)
	requireOK(t, err)
	if row.ID != id || row.Status != models.VideoReady || row.PlaybackURL == nil || !strings.Contains(*row.PlaybackURL, "/videos/") {
		t.Fatal("expected permanent playback")
	}
	return id
}

func TestVideoQuota_Postgres(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	for i := 0; i < 10; i++ {
		id := f.reserve(t, 0)
		requireOK(t, f.svc.Cancel(ctx, id, f.owner))
		requireOK(t, f.svc.Cancel(ctx, id, f.owner))
		if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errConflict) {
			t.Fatal(err)
		}
		a := query.Use(f.db).VideoUploadAttempt
		_, err := a.WithContext(ctx).Where(a.ID.Eq(id)).UpdateSimple(a.CreatedAt.Value(time.Now().Add(-time.Duration(9-i) * time.Hour)))
		requireOK(t, err)
	}
	requireOK(t, f.db.Unscoped().Delete(&generated.SetLog{ID: f.sets[0]}).Error)
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[1], f.owner, uploadRequest()); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("eleventh attempt: %v", err)
	}
	limits := testLimits()
	limits.MaxPerDay = 3
	_, err := NewService(f.repo, f.store, limits, silentLogger()).CreateUpload(ctx, f.session, f.sets[1], f.owner, uploadRequest())
	var quota *quotaError
	if !errors.As(err, &quota) || quota.retryAfterSeconds < 22*3600-60 || quota.retryAfterSeconds > 22*3600+1 {
		t.Fatalf("expected 22h, got %+v", quota)
	}
	a := query.Use(f.db).VideoUploadAttempt
	_, err = a.WithContext(ctx).Where(a.UserID.Eq(f.owner)).UpdateSimple(a.CreatedAt.Value(time.Now().Add(-25 * time.Hour)))
	requireOK(t, err)
	f.reserve(t, 1)
}

func TestConcurrentFifthSlot(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	for i := 0; i < 4; i++ {
		f.publish(t, i)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	var uploads [2]*CreateVideoUploadResponse
	var errs [2]error
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			uploads[i], errs[i] = f.svc.CreateUpload(ctx, f.session, f.sets[4+i], f.owner, uploadRequest())
		}()
	}
	close(start)
	wg.Wait()
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	requireOK(t, errs[winner])
	if !errors.Is(errs[1-winner], errInProgress) {
		t.Fatalf("other reservation: %v", errs[1-winner])
	}
	_, err := f.svc.Finalize(ctx, uploads[winner].Video.ID, f.owner)
	requireOK(t, err)
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[5-winner], f.owner, uploadRequest()); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatal(err)
	}
	f.publish(t, 0)
	limits := testLimits()
	limits.MaxPerUser = 4
	if _, err := NewService(f.repo, f.store, limits, silentLogger()).CreateUpload(ctx, f.session, f.sets[0], f.owner, uploadRequest()); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatal(err)
	}
}

func TestReplaceAbandonedUpload(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	old := f.reserve(t, 0)
	in := uploadRequest()
	reserve := func() (*CreateVideoUploadResponse, error) {
		return f.svc.CreateUpload(ctx, f.session, f.sets[1], f.owner, in)
	}
	var pending *pendingUploadError
	if _, err := reserve(); !errors.As(err, &pending) || pending.id != old {
		t.Fatal(err)
	}
	in.ReplacePendingID = &old
	next, err := reserve()
	requireOK(t, err)
	retry, err := reserve()
	requireOK(t, err)
	if retry.Video.ID != next.Video.ID {
		t.Fatal("replacement retry spent another attempt")
	}
	if _, err := f.svc.Finalize(ctx, old, f.owner); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	in.RequestID = ptr(uuid.New())
	if _, err := reserve(); !errors.Is(err, errConflict) {
		t.Fatal("stale confirmation", err)
	}
	in.ReplacePendingID = &next.Video.ID
	_, _, err = f.repo.Claim(ctx, next.Video.ID, f.owner)
	requireOK(t, err)
	if _, err := reserve(); !errors.Is(err, errInProgress) || errors.As(err, &pending) {
		t.Fatal("live verifier", err)
	}
}

func TestRetryReservationAndOwnership(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	in := uploadRequest()
	if _, err := f.svc.CreateUpload(ctx, uuid.New(), f.sets[0], f.owner, in); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatal(err)
	}
	f.store.presignPutFn = func(context.Context, string, string, int64, time.Time) (storage.PresignedUpload, error) {
		return storage.PresignedUpload{}, errors.New("sign failed")
	}
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[0], f.owner, in); err == nil {
		t.Fatal("expected signing failure")
	}
	f.store.presignPutFn = nil
	first, err := f.svc.CreateUpload(ctx, f.session, f.sets[0], f.owner, in)
	requireOK(t, err)
	again, err := f.svc.CreateUpload(ctx, f.session, f.sets[0], f.owner, in)
	requireOK(t, err)
	id := first.Video.ID
	if id != again.Video.ID || !again.GrantExpiresAt.Equal(first.GrantExpiresAt) || !again.FinalizeBy.Equal(first.FinalizeBy) {
		t.Fatal("reissued attempt or extended deadline")
	}
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[1], f.owner, in); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	in.SizeBytes++
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[0], f.owner, in); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	if _, err := f.svc.Finalize(ctx, id, uuid.New()); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatal(err)
	}
	if err := f.svc.Cancel(ctx, id, uuid.New()); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatal(err)
	}
	_, err = f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
	f.store.headFn = nil
	_, err = f.svc.Finalize(ctx, id, f.owner)
	requireOK(t, err)
	in.SizeBytes--
	if _, err := f.svc.CreateUpload(ctx, f.session, f.sets[0], f.owner, in); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
}

func TestReplacementPreservesReviewAndRetiresObjects(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	old := f.publish(t, 0)
	_, err := f.repo.MarkReviewed(ctx, old, f.owner)
	requireOK(t, err)
	link := &generated.CoachAthlete{ID: uuid.New(), CoachUserID: f.owner, AthleteUserID: f.owner}
	requireOK(t, f.db.Create(link).Error)
	note := &generated.CoachNote{ID: uuid.New(), AuthorUserID: f.owner, CoachAthleteID: link.ID, SetVideoID: &old, Body: "keep"}
	requireOK(t, f.db.Create(note).Error)
	checkOld := func() {
		rows, err := f.svc.ListForSession(ctx, f.session, f.owner)
		requireOK(t, err)
		if len(rows) != 1 || rows[0].ID != old || rows[0].ReviewedAt == nil || rows[0].PlaybackURL == nil || len(f.store.deleted) != 0 {
			t.Fatal("lost previous clip")
		}
	}
	id := f.reserve(t, 0)
	checkOld()
	head, copyFn := f.store.headFn, f.store.copyFn
	f.store.headFn = func(context.Context, string) (storage.HeadResult, error) {
		return storage.HeadResult{}, storage.ErrNotFound
	}
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errRetry) {
		t.Fatal(err)
	}
	f.store.headFn = head
	f.store.copyFn = func(string, string, string) error { return errors.New("lost copy response") }
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errRetry) {
		t.Fatal(err)
	}
	checkOld()
	f.store.copyFn = func(string, string, string) error { return storage.ErrSourceChanged }
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, apierr.ErrInvalidInput) {
		t.Fatal(err)
	}
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	checkOld()
	f.store.copyFn = copyFn
	next := f.publish(t, 0)
	var current generated.SetVideo
	requireOK(t, f.db.First(&current, next).Error)
	if current.ReviewedAt != nil || current.ReviewedByUserID != nil {
		t.Fatal("review transferred")
	}
	var saved generated.CoachNote
	requireOK(t, f.db.First(&saved, note.ID).Error)
	if saved.SetVideoID == nil || *saved.SetVideoID != old {
		t.Fatal("feedback lost")
	}
	var jobs []generated.VideoDeleteJob
	requireOK(t, f.db.Find(&jobs).Error)
	if len(jobs) != 6 || len(f.store.deleted) != 0 {
		t.Fatalf("jobs: %v, deletes: %v", jobs, f.store.deleted)
	}
	for _, job := range jobs {
		if job.State != models.VideoDeletePending || job.StorageKey == current.StorageKey {
			t.Fatal(job)
		}
		if strings.HasPrefix(job.StorageKey, "staging/") && !job.DueAt.After(time.Now()) {
			t.Fatal("early staging deletion")
		}
	}
}

func TestStaleVerifierAndDeleteDuringReplacement(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	old := f.publish(t, 0)
	id := f.reserve(t, 0)
	a, _, err := f.repo.Claim(ctx, id, f.owner)
	requireOK(t, err)
	requireOK(t, f.repo.PrepareCopy(ctx, a, "videos/unused"))
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	q := query.Use(f.db).VideoUploadAttempt
	_, err = q.WithContext(ctx).Where(q.ID.Eq(id)).UpdateSimple(q.LeaseUntil.Value(time.Now().Add(-time.Second)))
	requireOK(t, err)
	next, _, err := f.repo.Claim(ctx, id, f.owner)
	requireOK(t, err)
	if _, err := f.repo.Finish(ctx, a, "videos/unused", nil, testLimits()); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	requireOK(t, f.repo.PrepareCopy(ctx, next, "videos/new"))
	if err := f.svc.Delete(ctx, old, uuid.New()); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatal(err)
	}
	requireOK(t, f.svc.Delete(ctx, old, f.owner))
	if _, err := f.repo.Finish(ctx, next, "videos/new", nil, testLimits()); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	rows, err := f.svc.ListForSession(ctx, f.session, f.owner)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("deleted clip replaced")
	}
}

func TestExpiredReservation(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	id := f.reserve(t, 0)
	q := query.Use(f.db).VideoUploadAttempt
	past := time.Now().Add(-time.Hour)
	_, err := q.WithContext(ctx).Where(q.ID.Eq(id)).UpdateSimple(q.CreatedAt.Value(past), q.GrantExpiresAt.Value(past), q.FinalizeBy.Value(past))
	requireOK(t, err)
	if _, err := f.svc.Finalize(ctx, id, f.owner); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	f.reserve(t, 1)
}

func TestLegacyCutover(t *testing.T) {
	var f *uploadFixture
	var ready uuid.UUID
	db := testdb.NewWithSeed(t, 4, func(db *gorm.DB) {
		f = seedUploads(t, db)
		for i, status := range []string{"ready", "pending", "failed", "ready"} {
			id := uuid.New()
			row := &generated.SetVideo{ID: id, UserID: f.owner, SetLogID: f.sets[i], StorageKey: "users/" + f.owner.String() + "/set-videos/" + id.String() + ".mp4", Status: status}
			if i == 0 {
				ready = id
				row.SizeBytes = ptr(int64(200 << 20))
			}
			if i == 3 {
				row.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
			}
			requireOK(t, db.Create(row).Error)
		}
	})
	ctx := t.Context()
	rows, err := f.svc.ListForSession(ctx, f.session, f.owner)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != ready {
		t.Fatal("legacy visibility", rows)
	}
	f.store.headFn = nil
	_, err = f.svc.Finalize(ctx, ready, f.owner)
	requireOK(t, err)
	var objects []generated.VideoObject
	requireOK(t, db.Find(&objects).Error)
	if len(objects) != 3 {
		t.Fatal("legacy objects", objects)
	}
	limits := testLimits()
	limits.MaxPerDay = 4
	_, err = NewService(f.repo, f.store, limits, silentLogger()).CreateUpload(ctx, f.session, f.sets[1], f.owner, uploadRequest())
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatal("lost legacy history", err)
	}
	requireOK(t, f.svc.Delete(ctx, ready, f.owner))
	var job generated.VideoDeleteJob
	requireOK(t, db.First(&job).Error)
	if job.State != models.VideoDeletePending {
		t.Fatal("legacy delete", job)
	}
	var legacy generated.VideoObject
	requireOK(t, db.Where("storage_key=?", job.StorageKey).First(&legacy).Error)
	if !recognized(&legacy, nil) || legacy.State != models.VideoObjectRetired {
		t.Fatal("legacy ownership was not retained")
	}
}

func TestFinalizeRaceAndRollback(t *testing.T) {
	f := newUploadFixture(t)
	ctx := t.Context()
	original := f.publish(t, 0)
	id := f.reserve(t, 0)
	started, release := make(chan struct{}), make(chan struct{})
	f.store.copyFn = func(string, string, string) error { close(started); <-release; return nil }
	done := make(chan error, 1)
	go func() { _, err := f.svc.Finalize(ctx, id, f.owner); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("copy never started", err)
	case <-time.After(10 * time.Second):
		t.Fatal("copy timed out")
	}
	_, err := f.svc.Finalize(ctx, id, f.owner)
	close(release)
	if !errors.Is(err, errBusy) {
		t.Fatal("concurrent finalize", err)
	}
	requireOK(t, <-done)
	rows, err := f.svc.ListForSession(ctx, f.session, f.owner)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != id || rows[0].ID == original {
		t.Fatal("race result", rows)
	}

	next := f.reserve(t, 0)
	a, _, err := f.repo.Claim(ctx, next, f.owner)
	requireOK(t, err)
	requireOK(t, f.repo.PrepareCopy(ctx, a, "videos/intended"))
	if _, err := f.repo.Finish(ctx, a, "videos/untracked", nil, testLimits()); !errors.Is(err, errConflict) {
		t.Fatal("untracked copy published", err)
	}
	rows, err = f.svc.ListForSession(ctx, f.session, f.owner)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatal("swap did not roll back", rows)
	}
	requireOK(t, f.svc.Cancel(ctx, next, f.owner))
}

func TestParentRemovedDuringCopy(t *testing.T) {
	f := newUploadFixture(t)
	id := f.reserve(t, 0)
	f.store.copyFn = func(string, string, string) error { return f.db.Delete(&generated.SetLog{ID: f.sets[0]}).Error }
	if _, err := f.svc.Finalize(t.Context(), id, f.owner); !errors.Is(err, apierr.ErrNotFound) {
		t.Fatal(err)
	}
	var jobs []generated.VideoDeleteJob
	requireOK(t, f.db.Find(&jobs).Error)
	if len(jobs) != 2 {
		t.Fatal("lost cleanup records", jobs)
	}
}

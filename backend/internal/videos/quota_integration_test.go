package videos

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
	"github.com/thompsonlogan/fitlytics/backend/internal/testdb"
)

func TestVideoQuota_Postgres(t *testing.T) {
	db := testdb.New(t)
	owner, exercise, session, entry, set := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	for _, row := range []any{
		&generated.User{ID: owner, WorkosUserID: owner.String(), DisplayName: "Test", UnitPreference: "metric", Timezone: "UTC"},
		&generated.Exercise{ID: exercise, Name: "Squat", CreatedByUserID: &owner, PrimaryMuscles: []string{"quads"}},
		&generated.Session{ID: session, UserID: owner, State: models.SessionInProgress, StartedAt: &now},
		&generated.SessionExercise{ID: entry, SessionID: session, Sequence: 1, ExerciseID: exercise, ExerciseNameSnapshot: "Squat"},
		&generated.SetLog{ID: set, SessionExerciseID: entry, UserID: owner, ExerciseID: exercise, Sequence: 1, SetType: "working", State: "pending"},
	} {
		if err := db.Omit("CanonicalRefFlag").Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	repo := NewRepository(db)
	reserve := func(limit int, createdAt time.Time) (uuid.UUID, error) {
		id := uuid.New()
		_, err := repo.CreateUpload(ctx, owner, &generated.SetVideo{ID: id, UserID: owner, SetLogID: set, Status: models.VideoPending, StorageKey: id.String(), CreatedAt: createdAt}, 5, limit)
		return id, err
	}
	// Each replacement soft-deletes the previous attempt. Fail the last
	// reservation too, so neither status nor visibility can hide history.
	for i := 1; i <= 10; i++ {
		id, err := reserve(10, now.Add(-time.Duration(10-i)*time.Hour))
		if err != nil {
			t.Fatalf("attempt %d: %v", i, err)
		}
		if i == 10 {
			if err := repo.MarkFailed(ctx, id); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.MarkReady(ctx, id, 123); !errors.Is(err, errNoLongerPending) {
				t.Fatalf("revived failed upload: %v", err)
			}
		}
	}
	if _, err := reserve(10, now); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("eleventh attempt: %v", err)
	}

	// The third newest attempt is two hours old, so it expires in 22 hours.
	_, err := reserve(3, now)
	var quota *quotaError
	if !errors.As(err, &quota) || quota.retryAfterSeconds < 22*3600-60 || quota.retryAfterSeconds > 22*3600 {
		t.Fatalf("expected a 22h wait at lower limit, got %+v", quota)
	}
	sv := query.Use(db).SetVideo
	if _, err := sv.WithContext(ctx).Unscoped().Where(sv.UserID.Eq(owner)).
		UpdateSimple(sv.CreatedAt.Value(now.Add(-25 * time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err := reserve(3, now); err != nil {
		t.Fatalf("expired attempts blocked upload: %v", err)
	}
}

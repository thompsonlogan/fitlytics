package history

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/testdb"
)

// seeder inserts logged exercises, each in its own session a day after the last.
type seeder struct {
	t      *testing.T
	db     *gorm.DB
	userID uuid.UUID
	day    time.Time
}

type seedSet struct {
	kind    string // set_type, default working
	state   string // default completed
	reps    *int32
	load    *float64
	rpe     *float64
	video   string // set_videos.status, none when empty
	deleted bool
}

func (s *seeder) create(row any) {
	s.t.Helper()
	// canonical_ref_flag is a generated column.
	if err := s.db.Omit("CanonicalRefFlag").Create(row).Error; err != nil {
		s.t.Fatal(err)
	}
}

func (s *seeder) user() uuid.UUID {
	s.t.Helper()
	id := uuid.New()
	s.create(&generated.User{ID: id, WorkosUserID: id.String(), DisplayName: "Test", UnitPreference: "metric", Timezone: "UTC"})
	return id
}

func (s *seeder) log(name, muscle string, sets ...seedSet) {
	s.t.Helper()
	s.day = s.day.AddDate(0, 0, 1)

	exerciseID, sessionID, entryID := uuid.New(), uuid.New(), uuid.New()
	s.create(&generated.Exercise{ID: exerciseID, Name: name, CreatedByUserID: &s.userID, PrimaryMuscles: []string{muscle}})
	s.create(&generated.Session{ID: sessionID, UserID: s.userID, State: models.SessionInProgress, StartedAt: &s.day})
	s.create(&generated.SessionExercise{ID: entryID, SessionID: sessionID, Sequence: 1, ExerciseID: exerciseID, ExerciseNameSnapshot: name})

	for i, set := range sets {
		row := generated.SetLog{
			ID: uuid.New(), SessionExerciseID: entryID, UserID: s.userID, ExerciseID: exerciseID,
			Sequence: int32(i + 1), SetType: set.kind, State: set.state,
			RepsActual: set.reps, ActualLoadKg: set.load, ActualRpe: set.rpe,
		}
		if row.SetType == "" {
			row.SetType = "working"
		}
		if row.State == "" {
			row.State = models.SetLogCompleted
		}
		if row.State == models.SetLogCompleted {
			row.CompletedAt = &s.day
		}
		if set.deleted {
			row.DeletedAt = gorm.DeletedAt{Time: s.day, Valid: true}
		}
		s.create(&row)
		if set.video != "" {
			s.create(&generated.SetVideo{ID: uuid.New(), SetLogID: row.ID, UserID: s.userID, Status: set.video, StorageKey: row.ID.String()})
		}
	}
}

func ptr[T any](v T) *T { return &v }

func names(page *HistoryPage) []string {
	out := []string{}
	for _, e := range page.Entries {
		out = append(out, e.Exercise)
	}
	return out
}

func TestHistory_Postgres(t *testing.T) {
	db := testdb.New(t)
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := &seeder{t: t, db: db, day: start}

	s.userID = s.user()
	s.log("Someone else's squat", "quads", seedSet{load: ptr(300.0)})

	s.userID = s.user()
	s.log("Squat", "quads", // Jan 3
		seedSet{load: ptr(100.0)},
		seedSet{state: models.SetLogSkipped, load: ptr(150.0), video: models.VideoReady})
	s.log("Pull-up", "lats", // Jan 4
		seedSet{},
		seedSet{rpe: ptr(8.0), video: models.VideoReady})
	s.log("Bench", "chest", // Jan 5
		seedSet{kind: models.SetTypeWarmup, load: ptr(200.0), video: models.VideoReady},
		seedSet{load: ptr(120.0)},
		seedSet{load: ptr(120.0), rpe: ptr(9.0), video: models.VideoPending},
		seedSet{load: ptr(250.0), deleted: true})
	s.log("50% Deadlift", "hamstrings", // Jan 6
		seedSet{state: models.SetLogPending, reps: ptr(int32(5)), load: ptr(110.0)},
		seedSet{state: models.SetLogPending})
	s.log("Only skipped", "chest", seedSet{state: models.SetLogSkipped, load: ptr(90.0), rpe: ptr(7.0)})
	s.log("Only warm-ups", "chest", seedSet{kind: models.SetTypeWarmup, load: ptr(40.0)})
	s.log("Untouched", "chest", seedSet{state: models.SetLogPending})

	svc := NewService(NewRepository(db))
	list := func(t *testing.T, p ListParams) *HistoryPage {
		t.Helper()
		p.Limit = cmp.Or(p.Limit, defaultLimit)
		p.OrderBy = cmp.Or(p.OrderBy, OrderByDate)
		p.Order = cmp.Or(p.Order, models.SortDesc)
		page, err := svc.List(context.Background(), s.userID, p)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	t.Run("filters, sorts and pages", func(t *testing.T) {
		from, to := start.AddDate(0, 0, 3), start.AddDate(0, 0, 4)
		tests := []struct {
			name   string
			params ListParams
			want   []string
			total  int64
		}{
			{"newest first", ListParams{}, []string{"50% Deadlift", "Bench", "Pull-up", "Squat"}, 4},
			{"heaviest performed set first, no load last", ListParams{OrderBy: OrderByWeight},
				[]string{"Bench", "50% Deadlift", "Squat", "Pull-up"}, 4},
			{"lightest first, no load still last", ListParams{OrderBy: OrderByWeight, Order: models.SortAsc},
				[]string{"Squat", "50% Deadlift", "Bench", "Pull-up"}, 4},
			{"by name", ListParams{OrderBy: OrderByExercise, Order: models.SortAsc},
				[]string{"50% Deadlift", "Bench", "Pull-up", "Squat"}, 4},
			{"filmed ignores warm-ups, skipped sets and unfinished uploads", ListParams{Filmed: true}, []string{"Pull-up"}, 1},
			{"muscle", ListParams{Muscle: "chest"}, []string{"Bench"}, 1},
			{"search is literal", ListParams{Search: "0% DEAD"}, []string{"50% Deadlift"}, 1},
			{"search wildcards don't match", ListParams{Search: "s%t"}, []string{}, 0},
			{"dates are inclusive", ListParams{From: &from, To: &to}, []string{"Bench", "Pull-up"}, 2},
			{"second page", ListParams{Limit: 3, Offset: 3}, []string{"Squat"}, 4},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				page := list(t, tt.params)
				if got := names(page); !slices.Equal(got, tt.want) || page.Total != tt.total {
					t.Errorf("want %q of %d, got %q of %d", tt.want, tt.total, got, page.Total)
				}
			})
		}
	})

	t.Run("summarizes performed sets only", func(t *testing.T) {
		tests := []struct {
			exercise string
			sets     int32
			load     *float64
			rpe      *float64
			filmed   []int32
		}{
			{"Squat", 1, ptr(100.0), nil, nil},
			{"Pull-up", 2, nil, ptr(8.0), []int32{1}},
			{"Bench", 2, ptr(120.0), ptr(9.0), nil},
			{"50% Deadlift", 1, ptr(110.0), nil, nil},
		}
		for _, tt := range tests {
			t.Run(tt.exercise, func(t *testing.T) {
				page := list(t, ListParams{Search: tt.exercise})
				if len(page.Entries) != 1 {
					t.Fatalf("want 1 entry, got %q", names(page))
				}
				e := page.Entries[0]
				var filmed []int32
				for _, v := range e.Videos {
					filmed = append(filmed, v.SetIndex)
				}
				if e.Sets != tt.sets || !reflect.DeepEqual(e.TopLoadKg, tt.load) ||
					!reflect.DeepEqual(e.TopRpe, tt.rpe) || !slices.Equal(filmed, tt.filmed) {
					t.Errorf("want %+v, got %+v", tt, e)
				}
			})
		}
	})

	t.Run("rejects an unknown muscle", func(t *testing.T) {
		_, err := svc.List(context.Background(), s.userID, ListParams{
			Muscle: "spleen", Limit: defaultLimit, OrderBy: OrderByDate, Order: models.SortDesc,
		})
		if !errors.Is(err, apierr.ErrInvalidInput) {
			t.Errorf("want ErrInvalidInput, got %v", err)
		}
	})
}

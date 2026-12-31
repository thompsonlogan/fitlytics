package history

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

type fakeRepo struct {
	called bool
	rows   []HistoryRow
	total  int64
	err    error
}

func (f *fakeRepo) List(context.Context, uuid.UUID, ListParams) ([]HistoryRow, int64, error) {
	f.called = true
	return f.rows, f.total, f.err
}

var validParams = ListParams{Limit: 15, OrderBy: OrderByDate, Order: models.SortDesc}

func TestService_RejectsInvalidParams(t *testing.T) {
	from := time.Now()
	to := from.Add(-time.Hour)

	for name, invalidate := range map[string]func(*ListParams){
		"limit too small": func(p *ListParams) { p.Limit = 0 },
		"limit too large": func(p *ListParams) { p.Limit = maxLimit + 1 },
		"negative offset": func(p *ListParams) { p.Offset = -1 },
		"orderBy":         func(p *ListParams) { p.OrderBy = "bogus" },
		"order":           func(p *ListParams) { p.Order = "sideways" },
		"from after to":   func(p *ListParams) { p.From, p.To = &from, &to },
	} {
		t.Run(name, func(t *testing.T) {
			p := validParams
			invalidate(&p)
			repo := &fakeRepo{}
			_, err := NewService(repo).List(context.Background(), uuid.New(), p)
			if !errors.Is(err, apierr.ErrInvalidInput) {
				t.Fatalf("want ErrInvalidInput, got %v", err)
			}
			if repo.called {
				t.Error("repo called with invalid params")
			}
		})
	}
}

func TestService_SummarizesEachRowByItsTopSet(t *testing.T) {
	set := func(seq int32, load, rpe *float64, video *generated.SetVideo) LoggedSet {
		return LoggedSet{SetLog: generated.SetLog{Sequence: seq, ActualLoadKg: load, ActualRpe: rpe}, Video: video}
	}
	clip := &generated.SetVideo{ID: uuid.New()}
	repo := &fakeRepo{total: 7, rows: []HistoryRow{
		{ExerciseNameSnapshot: "Squat", Sets: []LoggedSet{
			set(2, ptr(110.0), nil, nil),
			set(3, ptr(110.0), ptr(8.0), nil),
			set(4, ptr(100.0), ptr(9.0), clip),
		}},
		{ExerciseNameSnapshot: "Pull-up", Sets: []LoggedSet{set(1, nil, nil, nil)}},
	}}

	page, err := NewService(repo).List(context.Background(), uuid.New(), validParams)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := &HistoryPage{Total: 7, Limit: 15, Entries: []HistoryEntry{
		{Exercise: "Squat", Sets: 3, TopLoadKg: ptr(110.0), TopRpe: ptr(8.0),
			Videos: []HistoryVideo{{ID: clip.ID, SetIndex: 3, LoadKg: ptr(100.0), Rpe: ptr(9.0)}}},
		{Exercise: "Pull-up", Sets: 1, Videos: []HistoryVideo{}},
	}}
	if !reflect.DeepEqual(page, want) {
		t.Errorf("want %+v, got %+v", want, page)
	}
}

func TestService_RepoErrors(t *testing.T) {
	list := func(repoErr error) error {
		_, err := NewService(&fakeRepo{err: repoErr}).List(context.Background(), uuid.New(), validParams)
		return err
	}
	if err := list(ErrInvalidMuscle); !errors.Is(err, apierr.ErrInvalidInput) {
		t.Errorf("unknown muscle: want ErrInvalidInput, got %v", err)
	}
	dbDown := errors.New("db down")
	if err := list(dbDown); !errors.Is(err, dbDown) || errors.Is(err, apierr.ErrInvalidInput) {
		t.Errorf("db failure: got %v", err)
	}
}

package history

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
)

type fakeRepo struct {
	called    bool
	gotParams ListParams
	rows      []HistoryRow
	total     int64
	err       error
}

func (f *fakeRepo) List(_ context.Context, _ uuid.UUID, p ListParams) ([]HistoryRow, int64, error) {
	f.called = true
	f.gotParams = p
	return f.rows, f.total, f.err
}

func TestService_NormalizesParams(t *testing.T) {
	tests := []struct {
		name     string
		in, want ListParams
	}{
		{"defaults", ListParams{},
			ListParams{Limit: 15, OrderBy: "date", Order: "desc"}},
		{"clamps paging", ListParams{Limit: 500, Offset: -3},
			ListParams{Limit: 100, OrderBy: "date", Order: "desc"}},
		{"keeps valid values, trims search", ListParams{Limit: 40, Offset: 10, Query: " squat ", Muscle: "quads", Filmed: true, OrderBy: "weight", Order: "asc"},
			ListParams{Limit: 40, Offset: 10, Query: "squat", Muscle: "quads", Filmed: true, OrderBy: "weight", Order: "asc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepo{}
			page, err := NewService(repo).List(context.Background(), uuid.New(), tt.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if repo.gotParams != tt.want {
				t.Errorf("want %+v, got %+v", tt.want, repo.gotParams)
			}
			if page.Limit != tt.want.Limit || page.Offset != tt.want.Offset {
				t.Errorf("page echoes limit=%d offset=%d", page.Limit, page.Offset)
			}
		})
	}
}

func TestService_RejectsInvalidParams(t *testing.T) {
	from := time.Now()
	to := from.Add(-time.Hour)

	for name, p := range map[string]ListParams{
		"orderBy":       {OrderBy: "bogus"},
		"order":         {Order: "sideways"},
		"from after to": {From: &from, To: &to},
	} {
		t.Run(name, func(t *testing.T) {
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

func TestService_MapsPage(t *testing.T) {
	repo := &fakeRepo{total: 7, rows: []HistoryRow{{ExerciseNameSnapshot: "A"}, {ExerciseNameSnapshot: "B"}}}
	page, err := NewService(repo).List(context.Background(), uuid.New(), ListParams{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if page.Total != 7 || len(page.Entries) != 2 || page.Entries[0].Exercise != "A" || page.Entries[1].Exercise != "B" {
		t.Errorf("unexpected page: %+v", page)
	}
}

func TestService_RepoErrors(t *testing.T) {
	list := func(repoErr error) error {
		_, err := NewService(&fakeRepo{err: repoErr}).List(context.Background(), uuid.New(), ListParams{})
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

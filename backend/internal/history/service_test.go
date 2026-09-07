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
	gotOwner  uuid.UUID
	gotParams ListParams
	rows      []HistoryRow
	total     int64
	err       error
}

func (f *fakeRepo) List(_ context.Context, owner uuid.UUID, p ListParams) ([]HistoryRow, int64, error) {
	f.called = true
	f.gotOwner = owner
	f.gotParams = p
	return f.rows, f.total, f.err
}

func TestService_ClampsPagination(t *testing.T) {
	tests := []struct {
		name                  string
		inLimit, inOffset     int32
		wantLimit, wantOffset int32
	}{
		{"zero limit defaults", 0, 0, 25, 0},
		{"negative limit defaults", -5, 0, 25, 0},
		{"over-cap limit clamps", 500, 0, 100, 0},
		{"in-range limit kept", 40, 10, 40, 10},
		{"negative offset clamps", 25, -3, 25, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepo{total: 0}
			page, err := NewService(repo).List(context.Background(), uuid.New(),
				ListParams{Limit: tt.inLimit, Offset: tt.inOffset})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if repo.gotParams.Limit != tt.wantLimit || repo.gotParams.Offset != tt.wantOffset {
				t.Errorf("repo got limit=%d offset=%d, want %d/%d",
					repo.gotParams.Limit, repo.gotParams.Offset, tt.wantLimit, tt.wantOffset)
			}
			if page.Limit != tt.wantLimit || page.Offset != tt.wantOffset {
				t.Errorf("page limit=%d offset=%d, want %d/%d",
					page.Limit, page.Offset, tt.wantLimit, tt.wantOffset)
			}
		})
	}
}

func TestService_SortAndDirDefaults(t *testing.T) {
	repo := &fakeRepo{}
	if _, err := NewService(repo).List(context.Background(), uuid.New(), ListParams{Limit: 25}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.gotParams.OrderBy != "date" || repo.gotParams.Order != "desc" {
		t.Errorf("defaults: orderBy=%q order=%q, want date/desc", repo.gotParams.OrderBy, repo.gotParams.Order)
	}
}

func TestService_RejectsInvalidInputs(t *testing.T) {
	from := time.Now()
	to := from.Add(-time.Hour) // from after to

	tests := []struct {
		name string
		p    ListParams
	}{
		{"bad orderBy", ListParams{OrderBy: "bogus"}},
		{"bad order", ListParams{Order: "sideways"}},
		{"from after to", ListParams{From: &from, To: &to}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepo{}
			_, err := NewService(repo).List(context.Background(), uuid.New(), tt.p)
			if !errors.Is(err, apierr.ErrInvalidInput) {
				t.Fatalf("want ErrInvalidInput, got %v", err)
			}
			if repo.called {
				t.Error("repo should not be called on invalid input")
			}
		})
	}
}

func TestService_AcceptsValidFilters(t *testing.T) {
	repo := &fakeRepo{}
	from := time.Now().Add(-24 * time.Hour)
	to := time.Now()
	p := ListParams{
		Limit: 25, OrderBy: "weight", Order: "asc",
		Query: "  squat  ", Muscle: "quads", Filmed: true, From: &from, To: &to,
	}
	if _, err := NewService(repo).List(context.Background(), uuid.New(), p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repo.called {
		t.Fatal("repo should be called")
	}
	if repo.gotParams.Query != "squat" {
		t.Errorf("query not trimmed: %q", repo.gotParams.Query)
	}
	if repo.gotParams.Muscle != "quads" || repo.gotParams.OrderBy != "weight" {
		t.Errorf("valid filters altered: %+v", repo.gotParams)
	}
}

func TestService_MapsRowsAndCarriesTotal(t *testing.T) {
	se := uuid.New()
	repo := &fakeRepo{
		total: 7,
		rows: []HistoryRow{{
			SessionExerciseID: se,
			Exercise:          "Squat",
			PrimaryMuscles:    []string{"quads"},
		}},
	}
	page, err := NewService(repo).List(context.Background(), uuid.New(), ListParams{Limit: 25})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if page.Total != 7 {
		t.Errorf("total: want 7, got %d", page.Total)
	}
	if len(page.Entries) != 1 || page.Entries[0].ID != se || page.Entries[0].Exercise != "Squat" {
		t.Errorf("entries not mapped: %+v", page.Entries)
	}
}

// An unknown muscle isn't checked in the service (the DB enum is the source of
// truth); the repo surfaces ErrInvalidMuscle, which the service maps to a 400.
func TestService_MapsInvalidMuscleToBadRequest(t *testing.T) {
	repo := &fakeRepo{err: ErrInvalidMuscle}
	_, err := NewService(repo).List(context.Background(), uuid.New(),
		ListParams{Limit: 25, Muscle: "spleen"})
	if !errors.Is(err, apierr.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
}

func TestService_WrapsRepoError(t *testing.T) {
	sentinel := errors.New("db down")
	repo := &fakeRepo{err: sentinel}
	_, err := NewService(repo).List(context.Background(), uuid.New(), ListParams{Limit: 25})
	if !errors.Is(err, sentinel) {
		t.Fatalf("want wrapped repo error, got %v", err)
	}
	if errors.Is(err, apierr.ErrInvalidInput) {
		t.Error("repo failure should not surface as invalid input")
	}
}

package reference

import (
	"context"
	"errors"
	"testing"
)

type fakeRepo struct {
	calls   int
	muscles []string
	err     error
}

func (f *fakeRepo) ListMuscles(context.Context) ([]string, error) {
	f.calls++
	return f.muscles, f.err
}

func TestService_CachesAfterFirstLoad(t *testing.T) {
	repo := &fakeRepo{muscles: []string{"chest", "quads"}}
	svc := NewService(repo)

	first, err := svc.Muscles(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	second, err := svc.Muscles(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.calls != 1 {
		t.Errorf("repo should be hit once (cached), got %d calls", repo.calls)
	}
	if len(first) != 2 || len(second) != 2 || second[0] != "chest" {
		t.Errorf("unexpected results: %v / %v", first, second)
	}
}

func TestService_ErrorNotCached(t *testing.T) {
	repo := &fakeRepo{err: errors.New("boom")}
	svc := NewService(repo)

	if _, err := svc.Muscles(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	// A failed load must not poison the cache — a later call retries.
	repo.err = nil
	repo.muscles = []string{"chest"}
	got, err := svc.Muscles(context.Background())
	if err != nil {
		t.Fatalf("unexpected error on retry: %v", err)
	}
	if len(got) != 1 || repo.calls != 2 {
		t.Errorf("retry failed: got %v after %d calls", got, repo.calls)
	}
}

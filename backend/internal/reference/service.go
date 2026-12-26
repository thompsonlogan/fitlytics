package reference

import (
	"context"
	"fmt"
	"sync"
)

type Service interface {
	Muscles(ctx context.Context) ([]string, error)
}

// service caches the muscle list for the process lifetime: the enum only changes
// via a migration + redeploy, so a one-time load is safe and avoids hitting the
// catalog on every request.
type service struct {
	repo   Repository
	mu     sync.RWMutex
	cached []string
}

func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func (s *service) Muscles(ctx context.Context) ([]string, error) {
	s.mu.RLock()
	cached := s.cached
	s.mu.RUnlock()
	if cached != nil {
		return cached, nil
	}

	muscles, err := s.repo.ListMuscles(ctx)
	if err != nil {
		return nil, fmt.Errorf("load muscles: %w", err)
	}

	s.mu.Lock()
	s.cached = muscles
	s.mu.Unlock()
	return muscles, nil
}

package muscles

import (
	"context"
	"fmt"
)

type Service interface {
	List(ctx context.Context) (*MuscleList, error)
}

type service struct {
	repo Repository
}

func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func (s *service) List(ctx context.Context) (*MuscleList, error) {
	muscles, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list muscles: %w", err)
	}
	return &MuscleList{Muscles: muscles}, nil
}

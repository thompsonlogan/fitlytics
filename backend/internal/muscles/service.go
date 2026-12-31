package muscles

import (
	"context"
	"fmt"
	"strings"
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
	values, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list muscles: %w", err)
	}
	muscles := make([]Muscle, len(values))
	for i, v := range values {
		muscles[i] = Muscle{Value: v, DisplayName: displayName(v)}
	}
	return &MuscleList{Muscles: muscles}, nil
}

// "front_delts" → "Front delts"
func displayName(value string) string {
	words := strings.ReplaceAll(value, "_", " ")
	return strings.ToUpper(words[:1]) + words[1:]
}

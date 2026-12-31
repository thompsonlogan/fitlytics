package history

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
)

type Service interface {
	List(ctx context.Context, ownerUserID uuid.UUID, p ListParams) (*HistoryPage, error)
}

type service struct {
	repo Repository
}

func NewService(repo Repository) Service {
	return &service{repo: repo}
}

const (
	defaultLimit = 15
	maxLimit     = 100
)

func (s *service) List(ctx context.Context, ownerUserID uuid.UUID, p ListParams) (*HistoryPage, error) {
	if err := validateParams(p); err != nil {
		return nil, err
	}

	rows, total, err := s.repo.List(ctx, ownerUserID, p)
	if err != nil {
		if errors.Is(err, ErrInvalidMuscle) {
			return nil, fmt.Errorf("%w: unknown muscle", apierr.ErrInvalidInput)
		}
		return nil, fmt.Errorf("list history: %w", err)
	}

	entries := make([]HistoryEntry, len(rows))
	for i, row := range rows {
		entries[i] = mapHistoryRow(row)
	}
	return &HistoryPage{
		Entries: entries,
		Total:   total,
		Limit:   p.Limit,
		Offset:  p.Offset,
	}, nil
}

func validateParams(p ListParams) error {
	if p.Limit < 1 || p.Limit > maxLimit {
		return fmt.Errorf("%w: limit must be between 1 and %d", apierr.ErrInvalidInput, maxLimit)
	}
	if p.Offset < 0 {
		return fmt.Errorf("%w: offset must not be negative", apierr.ErrInvalidInput)
	}
	switch p.OrderBy {
	case OrderByDate, OrderByWeight, OrderByExercise:
	default:
		return fmt.Errorf("%w: orderBy must be one of date, weight, exercise", apierr.ErrInvalidInput)
	}
	switch p.Order {
	case models.SortAsc, models.SortDesc:
	default:
		return fmt.Errorf("%w: order must be one of asc, desc", apierr.ErrInvalidInput)
	}
	if p.From != nil && p.To != nil && p.From.After(*p.To) {
		return fmt.Errorf("%w: from must be on or before to", apierr.ErrInvalidInput)
	}
	return nil
}

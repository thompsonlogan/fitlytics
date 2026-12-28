package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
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
	p, err := normalizeParams(p)
	if err != nil {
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

func normalizeParams(p ListParams) (ListParams, error) {
	if p.Limit <= 0 {
		p.Limit = defaultLimit
	} else if p.Limit > maxLimit {
		p.Limit = maxLimit
	}
	if p.Offset < 0 {
		p.Offset = 0
	}

	p.Query = strings.TrimSpace(p.Query)

	switch p.OrderBy {
	case "":
		p.OrderBy = "date"
	case "date", "weight", "exercise":
	default:
		return p, fmt.Errorf("%w: orderBy must be one of date, weight, exercise", apierr.ErrInvalidInput)
	}

	switch p.Order {
	case "":
		p.Order = "desc"
	case "asc", "desc":
	default:
		return p, fmt.Errorf("%w: order must be one of asc, desc", apierr.ErrInvalidInput)
	}

	if p.From != nil && p.To != nil && p.From.After(*p.To) {
		return p, fmt.Errorf("%w: from must be on or before to", apierr.ErrInvalidInput)
	}

	return p, nil
}

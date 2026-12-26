package reference

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

type Repository interface {
	ListMuscles(ctx context.Context) ([]string, error)
}

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

// ListMuscles reads the values of the `muscle` enum straight from the Postgres
// catalog, in declared order. This is deliberately a raw catalog query — pg_enum
// is a system table with no gen model, and reading it keeps the DB the single
// source of truth for the value set (no hand-maintained Go copy). `muscle` is a
// unique type name, so no schema qualifier is needed.
func (r *repository) ListMuscles(ctx context.Context) ([]string, error) {
	var labels []string
	err := r.db.WithContext(ctx).Raw(`
		SELECT e.enumlabel
		FROM pg_enum e
		JOIN pg_type t ON t.oid = e.enumtypid
		WHERE t.typname = 'muscle'
		ORDER BY e.enumsortorder`).Scan(&labels).Error
	if err != nil {
		return nil, fmt.Errorf("list muscle enum: %w", err)
	}
	return labels, nil
}

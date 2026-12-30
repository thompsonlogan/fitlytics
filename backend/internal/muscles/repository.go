package muscles

import (
	"context"

	"gorm.io/gorm"
)

type Repository interface {
	List(ctx context.Context) ([]string, error)
}

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

// List reads the values of the muscle enum, in declared order.
func (r *repository) List(ctx context.Context) ([]string, error) {
	var out []string
	err := r.db.WithContext(ctx).Raw("SELECT unnest(enum_range(null::muscle))::text").Scan(&out).Error
	return out, err
}

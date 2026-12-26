package reference

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB, PreferSimpleProtocol: true}),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	return gormDB, mock
}

const muscleEnumQuery = `SELECT e.enumlabel FROM pg_enum e JOIN pg_type t.*WHERE t.typname = 'muscle'.*ORDER BY e.enumsortorder`

func TestRepositoryListMuscles_ReturnsEnumOrder(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(muscleEnumQuery).
		WillReturnRows(sqlmock.NewRows([]string{"enumlabel"}).
			AddRow("chest").AddRow("front_delts").AddRow("quads"))

	got, err := NewRepository(db).ListMuscles(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"chest", "front_delts", "quads"}
	if len(got) != len(want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: want %q, got %q", i, want[i], got[i])
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryListMuscles_DBErrorBubbles(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(muscleEnumQuery).WillReturnError(errors.New("boom"))

	if _, err := NewRepository(db).ListMuscles(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

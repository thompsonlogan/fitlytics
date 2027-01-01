package videos

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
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

	gormDB, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 sqlDB,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	return gormDB, mock
}

func uuidArg(id uuid.UUID) driver.Value {
	return id.String()
}

func TestRepositoryListBySession_ProbesOwnershipThenJoins(t *testing.T) {
	db, mock := newMockDB(t)

	sessionID := uuid.New()
	ownerID := uuid.New()
	vid1, vid2 := uuid.New(), uuid.New()
	setLogID1, setLogID2 := uuid.New(), uuid.New()
	now := time.Now()

	// Ownership probe: sessions by (id, user_id).
	mock.ExpectQuery(`SELECT \* FROM "sessions" WHERE`).
		WithArgs(uuidArg(sessionID), uuidArg(ownerID), 1).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "user_id", "state", "created_at", "updated_at",
		}).AddRow(sessionID, ownerID, "in_progress", now, now))

	// JOIN query: set_videos + set_logs + session_exercises.
	mock.ExpectQuery(`SELECT .*"set_videos".* JOIN`).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "set_log_id", "user_id", "status", "storage_key", "created_at", "updated_at",
		}).
			AddRow(vid1, setLogID1, ownerID, "ready", "users/u/set-videos/a.mp4", now, now).
			AddRow(vid2, setLogID2, ownerID, "pending", "users/u/set-videos/b.mp4", now, now))

	rows, err := NewRepository(db).ListBySession(context.Background(), sessionID, ownerID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	if rows[0].ID != vid1 || rows[1].ID != vid2 {
		t.Errorf("unexpected row IDs: %v, %v", rows[0].ID, rows[1].ID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryListBySession_UnownedSessionShortCircuits(t *testing.T) {
	db, mock := newMockDB(t)

	sessionID := uuid.New()
	ownerID := uuid.New()

	// Ownership probe returns empty → short-circuit, no JOIN query.
	mock.ExpectQuery(`SELECT \* FROM "sessions" WHERE`).
		WithArgs(uuidArg(sessionID), uuidArg(ownerID), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// No further expectations — expectations met proves JOIN never ran.

	_, err := NewRepository(db).ListBySession(context.Background(), sessionID, ownerID)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("want ErrRecordNotFound, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

package history

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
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

const (
	countQuery    = `SELECT count\(\*\) FROM "session_exercises" INNER JOIN "sessions".*INNER JOIN "exercises".*WHERE`
	pageQuery     = `SELECT "session_exercises"\."id","session_exercises"\."session_id","sessions"\."started_at".*FROM "session_exercises" INNER JOIN "sessions".*ORDER BY.*LIMIT`
	setLogsQuery  = `SELECT \* FROM "set_logs" WHERE "set_logs"\."session_exercise_id" IN`
	setVideoQuery = `SELECT \* FROM "set_videos" WHERE "set_videos"\."set_log_id" IN`
)

// Column labels are the real (alias-free) result columns GORM scans by.
func pageRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "session_id", "started_at", "program_name_snapshot", "day_name_snapshot", "exercise_name_snapshot", "primary_muscles",
	})
}

func defaultParams() ListParams {
	return ListParams{Limit: 25, Offset: 0, OrderBy: "date", Order: "desc"}
}

func TestRepositoryList_AssemblesRowsWithLogsAndVideos(t *testing.T) {
	db, mock := newMockDB(t)

	ownerID := uuid.New()
	sessionID := uuid.New()
	se1, se2 := uuid.New(), uuid.New()
	log1, log2, log3 := uuid.New(), uuid.New(), uuid.New()
	vid1 := uuid.New()
	exID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(countQuery).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	mock.ExpectQuery(pageQuery).
		WillReturnRows(pageRows().
			AddRow(se1, sessionID, now, "Prog", "Day 1", "Squat", "{quads,glutes}").
			AddRow(se2, sessionID, now, "Prog", "Day 1", "Bench Press", "{chest}"))

	// Two logs for se1, one for se2.
	mock.ExpectQuery(setLogsQuery).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "session_exercise_id", "user_id", "exercise_id", "sequence", "set_type", "reps_actual", "actual_load_kg", "state",
		}).
			AddRow(log1, se1, ownerID, exID, 1, "working", 5, 100.0, "completed").
			AddRow(log2, se1, ownerID, exID, 2, "working", 5, 105.0, "completed").
			AddRow(log3, se2, ownerID, exID, 1, "working", 8, 60.0, "completed"))

	// A ready video attached to se1's second set.
	mock.ExpectQuery(setVideoQuery).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "set_log_id", "user_id", "status", "storage_key", "duration_sec", "note",
		}).
			AddRow(vid1, log2, ownerID, "ready", "k", 12.5, "cue"))

	rows, total, err := NewRepository(db).List(context.Background(), ownerID, defaultParams())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 2 {
		t.Errorf("total: want 2, got %d", total)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	if rows[0].SessionExerciseID != se1 || rows[0].SessionID != sessionID || len(rows[0].SetLogs) != 2 {
		t.Errorf("row 0: %+v", rows[0])
	}
	if len(rows[1].SetLogs) != 1 {
		t.Errorf("row 1 set logs: want 1, got %d", len(rows[1].SetLogs))
	}
	if len(rows[0].Videos) != 1 || rows[0].Videos[0].SetLogID != log2 {
		t.Errorf("row 0 videos: %+v", rows[0].Videos)
	}
	if len(rows[1].Videos) != 0 {
		t.Errorf("row 1 videos: want 0, got %d", len(rows[1].Videos))
	}
	if len(rows[0].PrimaryMuscles) != 2 || rows[0].PrimaryMuscles[0] != "quads" {
		t.Errorf("row 0 muscles: %+v", rows[0].PrimaryMuscles)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryList_EmptyPageSkipsChildQueries(t *testing.T) {
	db, mock := newMockDB(t)
	ownerID := uuid.New()

	mock.ExpectQuery(countQuery).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(pageQuery).
		WillReturnRows(pageRows())
	// No set_logs / set_videos queries expected.

	rows, total, err := NewRepository(db).List(context.Background(), ownerID, defaultParams())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 0 || len(rows) != 0 {
		t.Errorf("want empty result, got total=%d rows=%d", total, len(rows))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryList_AppliesFiltersInSQL(t *testing.T) {
	db, mock := newMockDB(t)
	ownerID := uuid.New()
	from := time.Now().Add(-90 * 24 * time.Hour)
	to := time.Now()

	filteredPage := `LOWER\("session_exercises"\."exercise_name_snapshot"\) LIKE.*` +
		`"exercises"\."primary_muscles" @> ARRAY.*::muscle\[\].*` +
		`INNER JOIN "set_videos".*"set_videos"\."status".*` +
		`"sessions"\."started_at" >=.*"sessions"\."started_at" <=`

	mock.ExpectQuery(countQuery).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(filteredPage).
		WillReturnRows(pageRows())

	p := ListParams{
		Limit: 25, Offset: 0, OrderBy: "date", Order: "desc",
		Query: "squat", Muscle: "quads", Filmed: true, From: &from, To: &to,
	}
	if _, _, err := NewRepository(db).List(context.Background(), ownerID, p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryList_InvalidMuscleEnumMapsToSentinel(t *testing.T) {
	db, mock := newMockDB(t)

	mock.ExpectQuery(countQuery).
		WillReturnError(&pgconn.PgError{
			Code:    pgerrcode.InvalidTextRepresentation,
			Message: `invalid input value for enum muscle: "spleen"`,
		})

	_, _, err := NewRepository(db).List(context.Background(), uuid.New(),
		ListParams{Limit: 25, OrderBy: "date", Order: "desc", Muscle: "spleen"})
	if !errors.Is(err, ErrInvalidMuscle) {
		t.Fatalf("want ErrInvalidMuscle, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRepositoryList_WeightSortUsesMaxAggregate(t *testing.T) {
	db, mock := newMockDB(t)
	ownerID := uuid.New()

	weightPage := `LEFT JOIN "set_logs".*GROUP BY.*` +
		`ORDER BY MAX\("set_logs"\."actual_load_kg"\) IS NULL,MAX\("set_logs"\."actual_load_kg"\) ASC,"session_exercises"\."id" ASC`

	mock.ExpectQuery(countQuery).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(weightPage).
		WillReturnRows(pageRows())

	p := ListParams{Limit: 25, Offset: 0, OrderBy: "weight", Order: "asc"}
	if _, _, err := NewRepository(db).List(context.Background(), ownerID, p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestLikeEscaper(t *testing.T) {
	if got := likeEscaper.Replace(`50%_a\b`); got != `50\%\_a\\b` {
		t.Errorf("got %q", got)
	}
}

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
	countQuery    = `SELECT count\(\*\) FROM "session_exercises" INNER JOIN "sessions".*WHERE "sessions"\."user_id" = `
	pageQuery     = `SELECT "session_exercises"\."id".*INNER JOIN "sessions".*WHERE "sessions"\."user_id" = .*ORDER BY "sessions"\."started_at" DESC,"session_exercises"\."id" DESC LIMIT`
	setLogsQuery  = `SELECT \* FROM "set_logs" WHERE "set_logs"\."session_exercise_id" IN .*"deleted_at" IS NULL ORDER BY "set_logs"\."sequence"`
	setVideoQuery = `SELECT \* FROM "set_videos" WHERE "set_videos"\."set_log_id" IN .*"deleted_at" IS NULL`
)

func expectCount(mock sqlmock.Sqlmock, n int) {
	mock.ExpectQuery(countQuery).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(n))
}

func pageRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "session_id", "started_at", "day_name_snapshot", "exercise_name_snapshot"})
}

func TestRepositoryList_AttachesSetsAndVideos(t *testing.T) {
	db, mock := newMockDB(t)
	sessionID, se1, se2 := uuid.New(), uuid.New(), uuid.New()
	log1, log2, log3 := uuid.New(), uuid.New(), uuid.New()

	expectCount(mock, 30)
	mock.ExpectQuery(pageQuery).WillReturnRows(pageRows().
		AddRow(se1, sessionID, time.Now(), "Day 1", "Squat").
		AddRow(se2, sessionID, time.Now(), "Day 1", "Bench Press"))
	mock.ExpectQuery(setLogsQuery).WillReturnRows(sqlmock.NewRows([]string{"id", "session_exercise_id"}).
		AddRow(log1, se1).
		AddRow(log3, se2).
		AddRow(log2, se1))
	mock.ExpectQuery(setVideoQuery).WillReturnRows(sqlmock.NewRows([]string{"id", "set_log_id"}).
		AddRow(uuid.New(), log2))

	rows, total, err := NewRepository(db).List(context.Background(), uuid.New(), ListParams{Limit: 25})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 30 || len(rows) != 2 {
		t.Fatalf("want 2 rows of 30, got %d of %d", len(rows), total)
	}
	if r := rows[0]; r.ID != se1 || r.SessionID != sessionID || r.ExerciseNameSnapshot != "Squat" {
		t.Errorf("row 0 not scanned: %+v", r)
	}
	if s := rows[0].Sets; len(s) != 2 || s[0].ID != log1 || s[0].Video != nil || s[1].ID != log2 || s[1].Video == nil {
		t.Errorf("row 0 sets: %+v", s)
	}
	if s := rows[1].Sets; len(s) != 1 || s[0].ID != log3 || s[0].Video != nil {
		t.Errorf("row 1 sets: %+v", s)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryList_PageSQL(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name   string
		params ListParams
		want   string
	}{
		{"filters", ListParams{Query: "squat", Muscle: "quads", Filmed: true, From: &now, To: &now},
			`LOWER\("session_exercises"\."exercise_name_snapshot"\) LIKE.*` +
				`"exercise_id" IN \(SELECT "exercises"\."id" FROM "exercises" WHERE "exercises"\."primary_muscles" @> ARRAY\[\$\d+\]::muscle\[\]\).*` +
				`JOIN "set_videos".*"set_videos"\."status" = .*` +
				`"started_at" >= .*"started_at" <= `},
		{"weight sort, entries without a load last", ListParams{OrderBy: "weight", Order: "desc"},
			`LEFT JOIN "set_logs".*GROUP BY.*ORDER BY MAX\("set_logs"\."actual_load_kg"\) IS NULL,` +
				`MAX\("set_logs"\."actual_load_kg"\) DESC,"session_exercises"\."id" DESC`},
		{"exercise sort", ListParams{OrderBy: "exercise", Order: "asc"},
			`ORDER BY "session_exercises"\."exercise_name_snapshot" ASC,"session_exercises"\."id" ASC`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDB(t)
			expectCount(mock, 0)
			mock.ExpectQuery(tt.want).WillReturnRows(pageRows())
			if _, _, err := NewRepository(db).List(context.Background(), uuid.New(), tt.params); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRepositoryList_UnknownMuscle(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(countQuery).WillReturnError(&pgconn.PgError{Code: pgerrcode.InvalidTextRepresentation})

	_, _, err := NewRepository(db).List(context.Background(), uuid.New(), ListParams{Muscle: "spleen"})
	if !errors.Is(err, ErrInvalidMuscle) {
		t.Fatalf("want ErrInvalidMuscle, got %v", err)
	}
}

func TestLikeEscaper(t *testing.T) {
	if got := likeEscaper.Replace(`50%_a\b`); got != `50\%\_a\\b` {
		t.Errorf("got %q", got)
	}
}

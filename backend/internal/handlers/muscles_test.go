package handlers

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const musclesQuery = `SELECT unnest\(enum_range\(null::muscle\)\)::text`

func getMuscles(t *testing.T, expect func(*sqlmock.ExpectedQuery)) *httptest.ResponseRecorder {
	t.Helper()

	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB, PreferSimpleProtocol: true}),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	expect(mock.ExpectQuery(musclesQuery))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/muscles", Muscles(db, slog.New(slog.NewTextHandler(io.Discard, nil))))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/muscles", nil))

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
	return w
}

func TestMuscles_ReturnsEnumInDeclaredOrder(t *testing.T) {
	w := getMuscles(t, func(q *sqlmock.ExpectedQuery) {
		q.WillReturnRows(sqlmock.NewRows([]string{"unnest"}).AddRow("quads").AddRow("chest"))
	})

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got, want := w.Body.String(), `{"muscles":["quads","chest"]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestMuscles_DBErrorIsNotLeaked(t *testing.T) {
	w := getMuscles(t, func(q *sqlmock.ExpectedQuery) {
		q.WillReturnError(errors.New("connection refused"))
	})

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "connection refused") {
		t.Errorf("body leaks the DB error: %s", w.Body.String())
	}
}

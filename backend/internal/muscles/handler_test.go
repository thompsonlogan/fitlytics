package muscles

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakeRepository struct {
	muscles []string
	err     error
}

func (f fakeRepository) List(context.Context) ([]string, error) { return f.muscles, f.err }

func get(repo Repository) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(NewService(repo), slog.New(slog.NewTextHandler(io.Discard, nil))).Register(r.Group("/api"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/reference/muscles", nil))
	return w
}

func TestList_ReturnsMusclesInOrder(t *testing.T) {
	w := get(fakeRepository{muscles: []string{"quads", "front_delts"}})
	want := `{"muscles":[{"value":"quads","display_name":"Quads"},{"value":"front_delts","display_name":"Front delts"}]}`
	if w.Code != http.StatusOK || w.Body.String() != want {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

func TestList_RepositoryErrorIsNotLeaked(t *testing.T) {
	w := get(fakeRepository{err: errors.New("connection refused")})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status: want 500, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "connection refused") {
		t.Errorf("body leaks the error: %s", w.Body)
	}
}

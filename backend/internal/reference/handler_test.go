package reference

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type fakeService struct {
	muscles []string
	err     error
}

func (f *fakeService) Muscles(context.Context) ([]string, error) {
	return f.muscles, f.err
}

func TestHandlerListMuscles_Success(t *testing.T) {
	svc := &fakeService{muscles: []string{"chest", "quads"}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/reference/muscles", nil)

	NewHandler(svc, silentLogger()).ListMuscles(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d", w.Code)
	}
	var resp MuscleList
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Muscles) != 2 || resp.Muscles[0] != "chest" {
		t.Errorf("body mismatch: %+v", resp)
	}
}

func TestHandlerListMuscles_ErrorReturns500(t *testing.T) {
	svc := &fakeService{err: errors.New("boom")}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/reference/muscles", nil)

	NewHandler(svc, silentLogger()).ListMuscles(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status: want 500, got %d", w.Code)
	}
}

package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

type fakeService struct {
	called    bool
	gotOwner  uuid.UUID
	gotParams ListParams
	page      *HistoryPage
	err       error
}

func (f *fakeService) List(_ context.Context, owner uuid.UUID, p ListParams) (*HistoryPage, error) {
	f.called = true
	f.gotOwner = owner
	f.gotParams = p
	return f.page, f.err
}

func get(svc Service, userID uuid.UUID, query string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{User: &generated.User{ID: userID}})
	})
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(r.Group("/api"))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/history?"+query, nil))
	return w
}

func TestHandlerList_BindsQueryAndScopesToCaller(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{page: &HistoryPage{Total: 1, Entries: []HistoryEntry{{Exercise: "Squat"}}}}
	w := get(svc, userID, "search=squat&muscle=quads&filmed=true&orderBy=weight&order=asc&limit=10&offset=20"+
		"&from=2026-01-01T05:00:00.000Z&to=2026-02-01T04:59:59.999Z")

	if w.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d (%s)", w.Code, w.Body)
	}
	if svc.gotOwner != userID {
		t.Errorf("owner: want %v, got %v", userID, svc.gotOwner)
	}
	p := svc.gotParams
	if p.From == nil || p.From.Day() != 1 || p.To == nil || p.To.Nanosecond() != 999e6 {
		t.Errorf("date range: from=%v to=%v", p.From, p.To)
	}
	p.From, p.To = nil, nil
	want := ListParams{Search: "squat", Muscle: "quads", Filmed: true, OrderBy: OrderByWeight, Order: models.SortAsc, Limit: 10, Offset: 20}
	if p != want {
		t.Errorf("params: want %+v, got %+v", want, p)
	}

	var page HistoryPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].Exercise != "Squat" {
		t.Errorf("body: %+v", page)
	}
}

func TestHandlerList_DefaultsToNewestFirst(t *testing.T) {
	svc := &fakeService{}
	get(svc, uuid.New(), "")
	if want := (ListParams{Limit: 15, OrderBy: OrderByDate, Order: models.SortDesc}); svc.gotParams != want {
		t.Errorf("params: want %+v, got %+v", want, svc.gotParams)
	}
}

func TestHandlerList_MalformedQueryReturns400(t *testing.T) {
	for _, query := range []string{"limit=abc", "offset=3000000000", "filmed=maybe", "from=not-a-date", "to=2026-13-99"} {
		t.Run(query, func(t *testing.T) {
			svc := &fakeService{}
			if w := get(svc, uuid.New(), query); w.Code != http.StatusBadRequest {
				t.Fatalf("status: want 400, got %d", w.Code)
			}
			if svc.called {
				t.Error("service called with a malformed query")
			}
		})
	}
}

func TestHandlerList_MapsServiceErrors(t *testing.T) {
	invalid := &fakeService{err: fmt.Errorf("%w: unknown muscle", apierr.ErrInvalidInput)}
	if w := get(invalid, uuid.New(), ""); w.Code != http.StatusBadRequest {
		t.Errorf("invalid input: want 400, got %d", w.Code)
	}
	if w := get(&fakeService{err: errors.New("db down")}, uuid.New(), ""); w.Code != http.StatusInternalServerError {
		t.Errorf("other error: want 500, got %d", w.Code)
	}
}

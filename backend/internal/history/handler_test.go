package history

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
	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func withPrincipal(c *gin.Context, userID uuid.UUID) {
	auth.SetPrincipal(c, &auth.Principal{User: &generated.User{ID: userID}})
}

type fakeService struct {
	gotOwner  uuid.UUID
	gotParams ListParams
	listFn    func(ctx context.Context, owner uuid.UUID, p ListParams) (*HistoryPage, error)
}

func (f *fakeService) List(ctx context.Context, owner uuid.UUID, p ListParams) (*HistoryPage, error) {
	f.gotOwner = owner
	f.gotParams = p
	if f.listFn != nil {
		return f.listFn(ctx, owner, p)
	}
	return &HistoryPage{Entries: []HistoryEntry{}, Limit: p.Limit, Offset: p.Offset}, nil
}

func newRequest(userID uuid.UUID, target string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	withPrincipal(c, userID)
	return c, w
}

func TestHandlerList_MalformedQueryParamsReturn400(t *testing.T) {
	cases := []string{
		"/api/history?limit=abc",
		"/api/history?offset=3000000000",
		"/api/history?offset=-",
		"/api/history?filmed=maybe",
		"/api/history?from=not-a-date",
		"/api/history?to=2026-13-99",
	}
	for _, target := range cases {
		t.Run(target, func(t *testing.T) {
			svc := &fakeService{}
			c, w := newRequest(uuid.New(), target)
			NewHandler(svc, silentLogger()).List(c)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status: want 400, got %d", w.Code)
			}
			if svc.gotOwner != uuid.Nil {
				t.Error("service should not be called on a malformed query")
			}
		})
	}
}

func TestHandlerList_InvalidInputFromServiceReturns400(t *testing.T) {
	svc := &fakeService{
		listFn: func(context.Context, uuid.UUID, ListParams) (*HistoryPage, error) {
			return nil, errors.Join(apierr.ErrInvalidInput, errors.New("unknown muscle"))
		},
	}
	c, w := newRequest(uuid.New(), "/api/history?muscle=spleen")
	NewHandler(svc, silentLogger()).List(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status: want 400, got %d", w.Code)
	}
}

func TestHandlerList_GenericErrorReturns500(t *testing.T) {
	svc := &fakeService{
		listFn: func(context.Context, uuid.UUID, ListParams) (*HistoryPage, error) {
			return nil, errors.New("db down")
		},
	}
	c, w := newRequest(uuid.New(), "/api/history")
	NewHandler(svc, silentLogger()).List(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status: want 500, got %d (body=%s)", w.Code, w.Body.String())
	}
}

func TestHandlerList_ParsesQueryAndScopesToPrincipal(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{}
	c, w := newRequest(userID,
		"/api/history?q=squat&muscle=quads&filmed=true&orderBy=weight&order=asc&limit=10&offset=20&from=2026-01-01&to=2026-02-01")
	NewHandler(svc, silentLogger()).List(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d (body=%s)", w.Code, w.Body.String())
	}
	// Owner comes from the principal, never the query.
	if svc.gotOwner != userID {
		t.Errorf("owner: want %v, got %v", userID, svc.gotOwner)
	}
	p := svc.gotParams
	if p.Query != "squat" || p.Muscle != "quads" || !p.Filmed {
		t.Errorf("filters not parsed: %+v", p)
	}
	if p.OrderBy != "weight" || p.Order != "asc" || p.Limit != 10 || p.Offset != 20 {
		t.Errorf("sort/paging not parsed: %+v", p)
	}
	if p.From == nil || p.To == nil || !p.From.Before(*p.To) {
		t.Errorf("date range not parsed: from=%v to=%v", p.From, p.To)
	}
}

func TestHandlerList_SuccessReturnsPage(t *testing.T) {
	se := uuid.New()
	svc := &fakeService{
		listFn: func(context.Context, uuid.UUID, ListParams) (*HistoryPage, error) {
			return &HistoryPage{
				Entries: []HistoryEntry{{ID: se, Exercise: "Squat"}},
				Total:   1,
				Limit:   25,
				Offset:  0,
			}, nil
		},
	}
	c, w := newRequest(uuid.New(), "/api/history")
	NewHandler(svc, silentLogger()).List(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status: want 200, got %d", w.Code)
	}
	var resp HistoryPage
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total != 1 || len(resp.Entries) != 1 || resp.Entries[0].ID != se {
		t.Errorf("body mismatch: %+v", resp)
	}
}

func TestHandlerRegister_MountsHistoryRoute(t *testing.T) {
	r := gin.New()
	g := r.Group("/api")
	g.Use(func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{User: &generated.User{ID: uuid.New()}})
		c.Next()
	})
	NewHandler(&fakeService{}, silentLogger()).Register(g)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("route not reachable; status %d (body=%s)", w.Code, w.Body.String())
	}
}

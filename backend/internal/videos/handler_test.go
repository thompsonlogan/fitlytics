package videos

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
	"github.com/thompsonlogan/fitlytics/backend/internal/middleware"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func init() { gin.SetMode(gin.TestMode) }

func withPrincipal(c *gin.Context, userID uuid.UUID) {
	auth.SetPrincipal(c, &auth.Principal{User: &generated.User{ID: userID}})
	middleware.SetResourceOwner(c, userID)
}

func newTestHandler(svc Service) *Handler {
	guard := func(c *gin.Context) {
		middleware.SetResourceOwner(c, auth.MustPrincipal(c).User.ID)
		c.Next()
	}
	return NewHandler(svc, testLimits(), guard, guard, silentLogger())
}

type fakeService struct {
	cancelFn       func(context.Context, uuid.UUID, uuid.UUID) error
	createFn       func(ctx context.Context, sessionID, setLogID, ownerID uuid.UUID, in CreateVideoUploadRequest) (*CreateVideoUploadResponse, error)
	finalizeFn     func(ctx context.Context, videoID, ownerID uuid.UUID) (*VideoResponse, error)
	listFn         func(ctx context.Context, sessionID, ownerID uuid.UUID) ([]VideoResponse, error)
	updateFn       func(ctx context.Context, videoID, ownerID uuid.UUID, in UpdateVideoRequest) (*VideoResponse, error)
	deleteFn       func(ctx context.Context, videoID, ownerID uuid.UUID) error
	markReviewedFn func(ctx context.Context, videoID, reviewerID uuid.UUID) (*VideoResponse, error)
}

func (f *fakeService) MarkReviewed(ctx context.Context, v, r uuid.UUID) (*VideoResponse, error) {
	return f.markReviewedFn(ctx, v, r)
}

func (f *fakeService) CreateUpload(ctx context.Context, s, l, o uuid.UUID, in CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
	return f.createFn(ctx, s, l, o, in)
}
func (f *fakeService) Finalize(ctx context.Context, v, o uuid.UUID) (*VideoResponse, error) {
	return f.finalizeFn(ctx, v, o)
}
func (f *fakeService) ListForSession(ctx context.Context, s, o uuid.UUID) ([]VideoResponse, error) {
	return f.listFn(ctx, s, o)
}
func (f *fakeService) UpdateNote(ctx context.Context, v, o uuid.UUID, in UpdateVideoRequest) (*VideoResponse, error) {
	return f.updateFn(ctx, v, o, in)
}
func (f *fakeService) Delete(ctx context.Context, v, o uuid.UUID) error {
	return f.deleteFn(ctx, v, o)
}

func newCtx(w *httptest.ResponseRecorder, method, body string, params gin.Params) *gin.Context {
	c, _ := gin.CreateTestContext(w)
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, "/", bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, "/", nil)
	}
	c.Request = r
	c.Params = params
	withPrincipal(c, uuid.New())
	return c
}

// ─── CreateUpload ───────────────────────────────────────────────────────────

func TestHandlerCreateUpload_InvalidSessionID(t *testing.T) {
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodPost, `{"filename":"a.mp4","content_type":"video/mp4","size_bytes":1}`, gin.Params{
		{Key: "sessionId", Value: "nope"},
		{Key: "setLogId", Value: uuid.NewString()},
	})

	newTestHandler(&fakeService{}).CreateUpload(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", w.Code)
	}
}

func TestHandlerCreateUpload_QuotaReturns429(t *testing.T) {
	svc := &fakeService{createFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
		return nil, ErrQuotaExceeded
	}}
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodPost, `{"filename":"a.mp4","content_type":"video/mp4","size_bytes":1}`, gin.Params{
		{Key: "sessionId", Value: uuid.NewString()},
		{Key: "setLogId", Value: uuid.NewString()},
	})

	newTestHandler(svc).CreateUpload(c)

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", w.Code)
	}
}

func TestHandlerCreateUpload_InvalidInputReturns400(t *testing.T) {
	svc := &fakeService{createFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
		return nil, apierr.ErrInvalidInput
	}}
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodPost, `{"filename":"a.mp4","content_type":"video/mp4","size_bytes":1}`, gin.Params{
		{Key: "sessionId", Value: uuid.NewString()},
		{Key: "setLogId", Value: uuid.NewString()},
	})

	newTestHandler(svc).CreateUpload(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", w.Code)
	}
}

func TestHandlerCreateUpload_Success201(t *testing.T) {
	svc := &fakeService{createFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
		return &CreateVideoUploadResponse{Video: VideoResponse{ID: uuid.New(), Status: "pending"}}, nil
	}}
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodPost, `{"filename":"a.mp4","content_type":"video/mp4","size_bytes":1}`, gin.Params{
		{Key: "sessionId", Value: uuid.NewString()},
		{Key: "setLogId", Value: uuid.NewString()},
	})

	newTestHandler(svc).CreateUpload(c)

	if w.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d", w.Code)
	}
}

// ─── Finalize / Delete ──────────────────────────────────────────────────────

func TestHandlerFinalize_NotFound404(t *testing.T) {
	svc := &fakeService{finalizeFn: func(context.Context, uuid.UUID, uuid.UUID) (*VideoResponse, error) {
		return nil, apierr.ErrNotFound
	}}
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodPost, "", gin.Params{{Key: "videoId", Value: uuid.NewString()}})

	newTestHandler(svc).Finalize(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", w.Code)
	}
}

func TestHandlerDelete_Success204(t *testing.T) {
	svc := &fakeService{deleteFn: func(context.Context, uuid.UUID, uuid.UUID) error { return nil }}
	w := httptest.NewRecorder()
	c := newCtx(w, http.MethodDelete, "", gin.Params{{Key: "videoId", Value: uuid.NewString()}})

	newTestHandler(svc).Delete(c)

	// c.Status sets the code without flushing when the handler is invoked
	// directly (the engine flushes in the normal request path), so assert the
	// status recorded on the gin writer rather than the recorder body status.
	if c.Writer.Status() != http.StatusNoContent {
		t.Fatalf("want 204, got %d", c.Writer.Status())
	}
}

func TestHandlerCreateUpload_QuotaProblemDetails(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		quota                  quotaError
		problem, retry, detail string
	}{
		{"at capacity", quotaError{limit: 7}, "urn:fitlytics:video-slots", "", "All 7 video slots"},
		{"above capacity", quotaError{limit: 5, aboveLimit: true}, "urn:fitlytics:video-slots", "", "more than 5 videos"},
		{"rolling limit", quotaError{limit: 3, retryAfterSeconds: 91}, "urn:fitlytics:video-daily-limit", "91", "3 upload attempts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeService{createFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, CreateVideoUploadRequest) (*CreateVideoUploadResponse, error) {
				return nil, &tc.quota
			}}
			w := httptest.NewRecorder()
			c := newCtx(w, http.MethodPost, `{"filename":"a.mp4","content_type":"video/mp4","size_bytes":1}`, gin.Params{
				{Key: "sessionId", Value: uuid.NewString()},
				{Key: "setLogId", Value: uuid.NewString()},
			})
			newTestHandler(svc).CreateUpload(c)
			var problem apierr.ProblemDetails
			if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			if w.Code != 429 || problem.Status != 429 || problem.Type != tc.problem || !strings.Contains(problem.Detail, tc.detail) || w.Header().Get("Retry-After") != tc.retry {
				t.Fatalf("unexpected response: %s, headers %v", w.Body, w.Header())
			}
		})
	}
}

func (f *fakeService) Cancel(ctx context.Context, id, owner uuid.UUID) error {
	return f.cancelFn(ctx, id, owner)
}

func TestCancelOwner(t *testing.T) {
	w := httptest.NewRecorder()
	id := uuid.New()
	c := newCtx(w, http.MethodDelete, "", gin.Params{{Key: "attemptId", Value: id.String()}})
	newTestHandler(&fakeService{cancelFn: func(_ context.Context, attempt, owner uuid.UUID) error {
		if attempt != id || owner != auth.MustPrincipal(c).User.ID {
			t.Fatal("wrong upload or owner")
		}
		return nil
	}}).Cancel(c)
	if c.Writer.Status() != http.StatusNoContent {
		t.Fatal(c.Writer.Status())
	}
}

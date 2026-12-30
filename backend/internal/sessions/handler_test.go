package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
	"github.com/thompsonlogan/fitlytics/backend/internal/middleware"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

// serve sends one request through the real routes. athleteID is what the
// program-read guard resolves, so it differs from the caller for a coach.
func serve(svc Service, callerID, athleteID uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{User: &generated.User{ID: callerID}})
	})
	guard := func(c *gin.Context) { middleware.SetResourceOwner(c, athleteID) }
	NewHandler(svc, guard, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(r.Group("/api"))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func TestHandler_RejectsMalformedRequests(t *testing.T) {
	id := uuid.NewString()
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/programs/x/days/" + id + "/sessions/current", ""},
		{http.MethodGet, "/api/programs/" + id + "/days/x/sessions/current", ""},
		{http.MethodPost, "/api/programs/x/days/" + id + "/sessions", ""},
		{http.MethodPost, "/api/programs/" + id + "/days/x/sessions", ""},
		{http.MethodGet, "/api/programs/x/day-completions", ""},
		{http.MethodPatch, "/api/sessions/x/set-logs/" + id, "{}"},
		{http.MethodPatch, "/api/sessions/" + id + "/set-logs/x", "{}"},
		{http.MethodPatch, "/api/sessions/" + id + "/set-logs/" + id, "not json"},
		{http.MethodPatch, "/api/sessions/x/set-logs", `{"updates":[]}`},
		{http.MethodPatch, "/api/sessions/" + id + "/set-logs", "not json"},
		{http.MethodPatch, "/api/sessions/x", "{}"},
		{http.MethodPatch, "/api/sessions/" + id, "not json"},
	} {
		t.Run(tt.method+" "+tt.path+" "+tt.body, func(t *testing.T) {
			w := serve(&fakeService{}, uuid.New(), uuid.New(), tt.method, tt.path, tt.body)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status: want 400, got %d (%s)", w.Code, w.Body)
			}
		})
	}
}

// routes holds a valid request per endpoint, shared by the tests below.
var (
	programID, dayID, sessionID, setLogID = uuid.New(), uuid.New(), uuid.New(), uuid.New()

	routes = map[string]struct{ method, path, body string }{
		"GetCurrentSession": {http.MethodGet, "/api/programs/" + programID.String() + "/days/" + dayID.String() + "/sessions/current", ""},
		"StartSession":      {http.MethodPost, "/api/programs/" + programID.String() + "/days/" + dayID.String() + "/sessions", ""},
		"GetCompletedDays":  {http.MethodGet, "/api/programs/" + programID.String() + "/day-completions", ""},
		"UpdateSetLog":      {http.MethodPatch, "/api/sessions/" + sessionID.String() + "/set-logs/" + setLogID.String(), `{"state":"completed"}`},
		"UpdateSetLogs":     {http.MethodPatch, "/api/sessions/" + sessionID.String() + "/set-logs", `{"updates":[{"set_log_id":"` + setLogID.String() + `","state":"completed"}]}`},
		"UpdateSession":     {http.MethodPatch, "/api/sessions/" + sessionID.String(), `{"notes":"felt good"}`},
	}
)

// recorder answers every call with err, or a body naming the ids it received.
func recorder(got *[]uuid.UUID, input *any, err error) *fakeService {
	session := func(in any, ids ...uuid.UUID) (*SessionResponse, error) {
		*got, *input = ids, in
		if err != nil {
			return nil, err
		}
		return &SessionResponse{ID: sessionID}, nil
	}
	return &fakeService{
		findCurrentFn: func(_ context.Context, p, d, o uuid.UUID) (*SessionResponse, error) { return session(nil, p, d, o) },
		ensureForDayFn: func(_ context.Context, p, d, o uuid.UUID) (*SessionResponse, error) {
			return session(nil, p, d, o)
		},
		updateSessionFn: func(_ context.Context, s, o uuid.UUID, in UpdateSessionRequest) (*SessionResponse, error) {
			return session(in, s, o)
		},
		updateSetLogFn: func(_ context.Context, s, l, o uuid.UUID, in UpdateSetLogRequest) (*SetLogResponse, error) {
			*got, *input = []uuid.UUID{s, l, o}, in
			return &SetLogResponse{ID: l}, err
		},
		updateSetLogsFn: func(_ context.Context, s, o uuid.UUID, in BatchUpdateSetLogsRequest) ([]SetLogResponse, error) {
			*got, *input = []uuid.UUID{s, o}, in
			return []SetLogResponse{{ID: setLogID}}, err
		},
		listCompletedDaysFn: func(_ context.Context, p, o uuid.UUID) ([]CompletedDayResponse, error) {
			*got, *input = []uuid.UUID{p, o}, nil
			return []CompletedDayResponse{{WeekSequence: 2, DaySequence: 3}}, err
		},
	}
}

func TestHandler_PassesIDsAndBodyToTheService(t *testing.T) {
	caller, athlete := uuid.New(), uuid.New()
	completed := UpdateSetLogRequest{State: ptr("completed")}

	for name, want := range map[string]struct {
		ids   []uuid.UUID
		input any
		body  any
	}{
		// Reads use the athlete the guard resolved; writes always use the caller.
		"GetCurrentSession": {[]uuid.UUID{programID, dayID, athlete}, nil, &SessionResponse{ID: sessionID}},
		"GetCompletedDays":  {[]uuid.UUID{programID, athlete}, nil, []CompletedDayResponse{{WeekSequence: 2, DaySequence: 3}}},
		"StartSession":      {[]uuid.UUID{programID, dayID, caller}, nil, &SessionResponse{ID: sessionID}},
		"UpdateSetLog":      {[]uuid.UUID{sessionID, setLogID, caller}, completed, &SetLogResponse{ID: setLogID}},
		"UpdateSetLogs": {[]uuid.UUID{sessionID, caller},
			BatchUpdateSetLogsRequest{Updates: []BatchUpdateSetLogItem{{SetLogID: setLogID, UpdateSetLogRequest: completed}}},
			[]SetLogResponse{{ID: setLogID}}},
		"UpdateSession": {[]uuid.UUID{sessionID, caller}, UpdateSessionRequest{Notes: ptr("felt good")}, &SessionResponse{ID: sessionID}},
	} {
		t.Run(name, func(t *testing.T) {
			var ids []uuid.UUID
			var input any
			req := routes[name]
			w := serve(recorder(&ids, &input, nil), caller, athlete, req.method, req.path, req.body)

			if w.Code != http.StatusOK {
				t.Fatalf("status: want 200, got %d (%s)", w.Code, w.Body)
			}
			if !reflect.DeepEqual(ids, want.ids) {
				t.Errorf("ids: want %v, got %v", want.ids, ids)
			}
			if !reflect.DeepEqual(input, want.input) {
				t.Errorf("input: want %+v, got %+v", want.input, input)
			}
			if body, _ := json.Marshal(want.body); w.Body.String() != string(body) {
				t.Errorf("body: want %s, got %s", body, w.Body)
			}
		})
	}
}

func TestHandler_MapsServiceErrors(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
		routes []string
	}{
		{apierr.ErrNotFound, http.StatusNotFound,
			[]string{"GetCurrentSession", "StartSession", "UpdateSetLog", "UpdateSetLogs", "UpdateSession"}},
		{apierr.ErrInvalidInput, http.StatusBadRequest,
			[]string{"UpdateSetLog", "UpdateSetLogs"}},
		{errors.New("kaboom"), http.StatusInternalServerError,
			[]string{"GetCurrentSession", "StartSession", "GetCompletedDays", "UpdateSetLog", "UpdateSetLogs", "UpdateSession"}},
	} {
		for _, name := range tt.routes {
			t.Run(name+" "+tt.err.Error(), func(t *testing.T) {
				var ids []uuid.UUID
				var input any
				req := routes[name]
				w := serve(recorder(&ids, &input, tt.err), uuid.New(), uuid.New(), req.method, req.path, req.body)
				if w.Code != tt.status {
					t.Errorf("status: want %d, got %d (%s)", tt.status, w.Code, w.Body)
				}
				if strings.Contains(w.Body.String(), "kaboom") {
					t.Errorf("body leaks the error: %s", w.Body)
				}
			})
		}
	}
}

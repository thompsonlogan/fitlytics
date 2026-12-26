package history

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
)

type Handler struct {
	service Service
	log     *slog.Logger
}

func NewHandler(service Service, log *slog.Logger) *Handler {
	return &Handler{service: service, log: log}
}

func (h *Handler) Register(rg *gin.RouterGroup) {
	rg.GET("/history", h.List)
}

// parseTime accepts an RFC3339 timestamp or a bare date (YYYY-MM-DD). A bare
// date is taken at the start of that day, UTC.
func parseTime(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", v)
}

func parseListParams(c *gin.Context) (ListParams, error) {
	p := ListParams{
		Query:   c.Query("q"),
		Muscle:  c.Query("muscle"),
		OrderBy: c.Query("orderBy"),
		Order:   c.Query("order"),
	}

	if v := c.Query("limit"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			return p, fmt.Errorf("invalid limit")
		}
		p.Limit = int32(n)
	}
	if v := c.Query("offset"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			return p, fmt.Errorf("invalid offset")
		}
		p.Offset = int32(n)
	}
	if v := c.Query("filmed"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return p, fmt.Errorf("invalid filmed")
		}
		p.Filmed = b
	}
	if v := c.Query("from"); v != "" {
		t, err := parseTime(v)
		if err != nil {
			return p, fmt.Errorf("invalid from")
		}
		p.From = &t
	}
	if v := c.Query("to"); v != "" {
		t, err := parseTime(v)
		if err != nil {
			return p, fmt.Errorf("invalid to")
		}
		p.To = &t
	}

	return p, nil
}

// List returns the caller's training log — one entry per logged
// exercise-performance — filtered, sorted, and paged by the query params.
//
// @Summary      List the athlete's training history
// @Description  Returns the caller's own logged exercise-performances (one row per session_exercise with at least one performed working set), newest first by default. Owner-scoped: always the authenticated user's own log. Supports full-text search on the exercise name, a primary-muscle filter, a filmed-only toggle, a session date range, sort by date/weight/exercise, and server-side paging. Loads are returned in kg.
// @Tags         History
// @Produce      json
// @Param        q       query     string  false  "Case-insensitive search on the exercise name"
// @Param        muscle  query     string  false  "Filter to a single primary muscle (a value of the muscle enum, e.g. quads)"
// @Param        filmed  query     bool    false  "When true, only entries that have a ready set video"
// @Param        from    query     string  false  "Range start — RFC3339 timestamp or YYYY-MM-DD (inclusive)"  Format(date-time)
// @Param        to      query     string  false  "Range end — RFC3339 timestamp or YYYY-MM-DD (inclusive)"    Format(date-time)
// @Param        orderBy  query    string  false  "Field to sort by"  Enums(date, weight, exercise)  default(date)
// @Param        order    query    string  false  "Sort direction"    Enums(asc, desc)               default(desc)
// @Param        limit   query     int     false  "Page size (default 25, max 100)"
// @Param        offset  query     int     false  "Rows to skip (default 0)"
// @Success      200  {object}  HistoryPage
// @Failure      400  {object}  apierr.ProblemDetails  "invalid query parameter"
// @Failure      401  {object}  apierr.ProblemDetails  "missing or invalid auth token"
// @Failure      500  {object}  apierr.ProblemDetails  "internal server error"
// @Security     BearerAuth
// @Router       /api/history [get]
func (h *Handler) List(c *gin.Context) {
	params, err := parseListParams(c)
	if err != nil {
		apierr.BadRequest(c, err.Error())
		return
	}

	principal := auth.MustPrincipal(c)

	page, err := h.service.List(c.Request.Context(), principal.User.ID, params)
	if err != nil {
		if errors.Is(err, apierr.ErrInvalidInput) {
			apierr.BadRequest(c, err.Error())
			return
		}
		h.log.ErrorContext(c.Request.Context(), "list history failed",
			slog.String("user_id", principal.User.ID.String()),
			slog.Any("error", err),
		)
		apierr.InternalServerError(c, "internal server error")
		return
	}

	c.JSON(http.StatusOK, page)
}

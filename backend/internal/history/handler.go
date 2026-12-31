package history

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
	"github.com/thompsonlogan/fitlytics/backend/internal/auth"
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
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

// List returns the caller's training log.
//
// @Summary      List the athlete's training history
// @Description  One entry per exercise the caller performed in a session, with its top set. Warm-ups and skipped sets don't count. Newest first by default. Loads are in kg.
// @Tags         History
// @Produce      json
// @Param        search   query     string  false  "Case-insensitive search on the exercise name"
// @Param        muscle   query     string  false  "Primary muscle (a value from /api/reference/muscles)"
// @Param        filmed   query     bool    false  "Only entries with a ready video of a performed set"
// @Param        from     query     string  false  "Earliest session start, inclusive (RFC 3339)"  Format(date-time)
// @Param        to       query     string  false  "Latest session start, inclusive (RFC 3339)"    Format(date-time)
// @Param        orderBy  query     string  false  "Field to sort by"  Enums(date, weight, exercise)  default(date)
// @Param        order    query     string  false  "Sort direction"    Enums(asc, desc)               default(desc)
// @Param        limit    query     int     false  "Page size"     minimum(1)  maximum(100)  default(15)
// @Param        offset   query     int     false  "Rows to skip"  minimum(0)  default(0)
// @Success      200  {object}  HistoryPage
// @Failure      400  {object}  apierr.ProblemDetails  "invalid query parameter"
// @Failure      401  {object}  apierr.ProblemDetails  "missing or invalid auth token"
// @Failure      500  {object}  apierr.ProblemDetails  "internal server error"
// @Security     BearerAuth
// @Router       /api/history [get]
func (h *Handler) List(c *gin.Context) {
	params := ListParams{Limit: defaultLimit, OrderBy: OrderByDate, Order: models.SortDesc}
	if err := c.ShouldBindQuery(&params); err != nil {
		apierr.BadRequest(c, "invalid query parameter")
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

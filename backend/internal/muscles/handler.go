package muscles

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
)

type Handler struct {
	service Service
	log     *slog.Logger
}

func NewHandler(service Service, log *slog.Logger) *Handler {
	return &Handler{service: service, log: log}
}

func (h *Handler) Register(rg *gin.RouterGroup) {
	rg.GET("/reference/muscles", h.List)
}

// List returns every muscle an exercise can train.
//
// @Summary      List muscle values
// @Tags         Reference
// @Produce      json
// @Success      200  {object}  MuscleList
// @Failure      401  {object}  apierr.ProblemDetails  "missing or invalid auth token"
// @Failure      500  {object}  apierr.ProblemDetails  "internal server error"
// @Security     BearerAuth
// @Router       /api/reference/muscles [get]
func (h *Handler) List(c *gin.Context) {
	list, err := h.service.List(c.Request.Context())
	if err != nil {
		h.log.ErrorContext(c.Request.Context(), "list muscles failed", slog.Any("error", err))
		apierr.InternalServerError(c, "internal server error")
		return
	}
	c.JSON(http.StatusOK, list)
}

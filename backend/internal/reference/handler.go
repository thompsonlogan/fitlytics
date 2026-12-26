package reference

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
	rg.GET("/reference/muscles", h.ListMuscles)
}

// ListMuscles returns the values of the `muscle` enum, in declared order.
//
// @Summary      List muscle values
// @Description  Returns the values of the DB `muscle` enum, in declared order. Reference data the frontend uses to populate muscle filters/selectors so it needn't hardcode the enum. Sourced from the Postgres catalog, so it always matches the schema.
// @Tags         Reference
// @Produce      json
// @Success      200  {object}  MuscleList
// @Failure      401  {object}  apierr.ProblemDetails  "missing or invalid auth token"
// @Failure      500  {object}  apierr.ProblemDetails  "internal server error"
// @Security     BearerAuth
// @Router       /api/reference/muscles [get]
func (h *Handler) ListMuscles(c *gin.Context) {
	muscles, err := h.service.Muscles(c.Request.Context())
	if err != nil {
		h.log.ErrorContext(c.Request.Context(), "list muscles failed", slog.Any("error", err))
		apierr.InternalServerError(c, "internal server error")
		return
	}
	c.JSON(http.StatusOK, MuscleList{Muscles: muscles})
}

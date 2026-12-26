package handlers

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
)

type MuscleList struct {
	Muscles []string `json:"muscles"`
} // @name MuscleList

// Muscles returns the values of the DB `muscle` enum, in declared order.
//
// @Summary      List muscle values
// @Tags         Reference
// @Produce      json
// @Success      200  {object}  MuscleList
// @Failure      401  {object}  apierr.ProblemDetails  "missing or invalid auth token"
// @Failure      500  {object}  apierr.ProblemDetails  "internal server error"
// @Security     BearerAuth
// @Router       /api/reference/muscles [get]
func Muscles(db *gorm.DB, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		var list MuscleList
		err := db.WithContext(c.Request.Context()).
			Raw("SELECT unnest(enum_range(null::muscle))::text").
			Scan(&list.Muscles).Error
		if err != nil {
			log.ErrorContext(c.Request.Context(), "list muscles failed", slog.Any("error", err))
			apierr.InternalServerError(c, "internal server error")
			return
		}
		c.JSON(http.StatusOK, list)
	}
}

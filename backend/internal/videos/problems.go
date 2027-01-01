package videos

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/thompsonlogan/fitlytics/backend/internal/apierr"
)

const (
	uploadsPausedProblem = "urn:fitlytics:uploads-paused"
	retryFinalizeProblem = "urn:fitlytics:retry-finalize"
	slotsFullProblem     = "urn:fitlytics:video-slots"
	dailyLimitProblem    = "urn:fitlytics:video-daily-limit"
)

func (h *Handler) writeServiceError(c *gin.Context, op string, err error, attrs ...slog.Attr) {
	var quota *quotaError
	var pending *pendingUploadError
	switch {
	case errors.As(err, &pending):
		c.Header("X-Pending-Upload-ID", pending.id.String())
		apierr.Conflict(c, "An unfinished upload is already reserved.")
	case errors.Is(err, errInProgress):
		apierr.Conflict(c, "Another video is being verified. Try again in a moment.")
	case errors.Is(err, errConflict):
		apierr.Conflict(c, errConflict.Error())
	case errors.Is(err, errPaused):
		apierr.RespondTyped(c, http.StatusServiceUnavailable, uploadsPausedProblem, "Video uploads are temporarily paused.")
	case errors.Is(err, errRetry), errors.Is(err, errBusy):
		c.Header("Retry-After", "2")
		status := http.StatusServiceUnavailable
		if errors.Is(err, errBusy) {
			status = http.StatusConflict
		}
		apierr.RespondTyped(c, status, retryFinalizeProblem, err.Error())
	case errors.Is(err, apierr.ErrNotFound):
		apierr.NotFound(c, "video not found")
	case errors.Is(err, apierr.ErrInvalidInput):
		apierr.BadRequest(c, err.Error())
	case errors.As(err, &quota):
		if quota.retryAfterSeconds > 0 {
			c.Header("Retry-After", strconv.FormatInt(quota.retryAfterSeconds, 10))
			apierr.RespondTyped(c, http.StatusTooManyRequests, dailyLimitProblem,
				fmt.Sprintf("You've reached the limit of %d upload attempts in 24 hours.", quota.limit))
			return
		}
		detail := fmt.Sprintf("All %d video slots are in use. Replace or delete a clip.", quota.limit)
		if quota.aboveLimit {
			detail = fmt.Sprintf("You have more than %d videos. Delete clips to get back within your limit.", quota.limit)
		}
		apierr.RespondTyped(c, http.StatusTooManyRequests, slotsFullProblem, detail)
	case errors.Is(err, ErrQuotaExceeded):
		apierr.TooManyRequests(c, "video quota exceeded")
	default:
		logAttrs := append([]slog.Attr{slog.Any("error", err)}, attrs...)
		h.log.LogAttrs(c.Request.Context(), slog.LevelError, op+" failed", logAttrs...)
		apierr.InternalServerError(c, "internal server error")
	}
}

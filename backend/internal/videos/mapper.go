package videos

import (
	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func mapVideo(v generated.SetVideo, playbackURL *string) VideoResponse {
	return VideoResponse{
		ID:               v.ID,
		SetLogID:         v.SetLogID,
		Status:           v.Status,
		ContentType:      v.ContentType,
		SizeBytes:        v.SizeBytes,
		DurationSec:      v.DurationSec,
		OriginalName:     v.OriginalName,
		Note:             v.Note,
		PlaybackURL:      playbackURL,
		CreatedAt:        v.CreatedAt,
		ReviewedAt:       v.ReviewedAt,
		ReviewedByUserID: v.ReviewedByUserID,
	}
}

func attemptVideo(a *generated.VideoUploadAttempt) *generated.SetVideo {
	return &generated.SetVideo{
		ID:           a.ID,
		SetLogID:     a.SetLogID,
		UserID:       a.UserID,
		Status:       models.VideoPending,
		CreatedAt:    a.CreatedAt,
		ContentType:  &a.ContentType,
		SizeBytes:    &a.SizeBytes,
		DurationSec:  a.DurationSec,
		OriginalName: a.OriginalName,
		Note:         a.Note,
	}
}

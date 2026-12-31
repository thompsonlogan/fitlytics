package history

import (
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
)

type HistoryPage struct {
	Entries []HistoryEntry `json:"entries"`
	Total   int64          `json:"total"`
	Limit   int32          `json:"limit"`
	Offset  int32          `json:"offset"`
} // @name HistoryPage

type HistoryEntry struct {
	ID          uuid.UUID      `json:"id"`
	SessionID   uuid.UUID      `json:"session_id"`
	Date        time.Time      `json:"date"`
	SessionName *string        `json:"session_name,omitempty"`
	Exercise    string         `json:"exercise"`
	Sets        int32          `json:"sets"`
	Reps        *int32         `json:"reps,omitempty"`
	TopLoadKg   *float64       `json:"top_load_kg,omitempty"`
	TopRpe      *float64       `json:"top_rpe,omitempty"`
	Videos      []HistoryVideo `json:"videos"`
} // @name HistoryEntry

type HistoryVideo struct {
	ID       uuid.UUID `json:"id"`
	SetIndex int32     `json:"set_index"`
	Reps     *int32    `json:"reps,omitempty"`
	LoadKg   *float64  `json:"load_kg,omitempty"`
	Rpe      *float64  `json:"rpe,omitempty"`
	Note     *string   `json:"note,omitempty"`
} // @name HistoryVideo

type OrderBy string

const (
	OrderByDate     OrderBy = "date"
	OrderByWeight   OrderBy = "weight"
	OrderByExercise OrderBy = "exercise"
)

type ListParams struct {
	Limit   int32            `form:"limit"`
	Offset  int32            `form:"offset"`
	Search  string           `form:"search"`
	Muscle  string           `form:"muscle"`
	Filmed  bool             `form:"filmed"`
	From    *time.Time       `form:"from"`
	To      *time.Time       `form:"to"`
	OrderBy OrderBy          `form:"orderBy"`
	Order   models.SortOrder `form:"order"`
}

package history

import (
	"time"

	"github.com/google/uuid"
)

type HistoryPage struct {
	Entries []HistoryEntry `json:"entries"`
	Total   int64          `json:"total"`
	Limit   int32          `json:"limit"`
	Offset  int32          `json:"offset"`
} // @name HistoryPage

type HistoryEntry struct {
	ID             uuid.UUID      `json:"id"`
	SessionID      uuid.UUID      `json:"session_id"`
	Date           time.Time      `json:"date"`
	SessionName    *string        `json:"session_name,omitempty"`
	ProgramName    *string        `json:"program_name,omitempty"`
	Exercise       string         `json:"exercise"`
	PrimaryMuscles []string       `json:"primary_muscles"`
	Sets           int32          `json:"sets"`
	Reps           *int32         `json:"reps,omitempty"`
	TopLoadKg      *float64       `json:"top_load_kg,omitempty"`
	TopRpe         *float64       `json:"top_rpe,omitempty"`
	Videos         []HistoryVideo `json:"videos"`
} // @name HistoryEntry

type HistoryVideo struct {
	ID          uuid.UUID `json:"id"`
	SetIndex    int32     `json:"set_index"`
	Reps        *int32    `json:"reps,omitempty"`
	LoadKg      *float64  `json:"load_kg,omitempty"`
	Rpe         *float64  `json:"rpe,omitempty"`
	DurationSec *float64  `json:"duration_sec,omitempty"`
	Note        *string   `json:"note,omitempty"`
} // @name HistoryVideo

type ListParams struct {
	Limit   int32
	Offset  int32
	Query   string
	Muscle  string
	Filmed  bool
	From    *time.Time
	To      *time.Time
	OrderBy string // field to sort by: date, weight, exercise
	Order   string // direction: asc, desc
}

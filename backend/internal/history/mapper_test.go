package history

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func ip(v int32) *int32     { return &v }
func fp(v float64) *float64 { return &v }
func sp(v string) *string   { return &v }

func workingSet(seID uuid.UUID, seq int32, reps *int32, load, rpe *float64) generated.SetLog {
	return generated.SetLog{
		ID:                uuid.New(),
		SessionExerciseID: seID,
		Sequence:          seq,
		SetType:           "working",
		RepsActual:        reps,
		ActualLoadKg:      load,
		ActualRpe:         rpe,
	}
}

func TestMapHistoryRow_AggregatesTopWorkingSet(t *testing.T) {
	se := uuid.New()
	row := HistoryRow{
		SessionExerciseID: se,
		Date:              time.Now(),
		Exercise:          "Squat",
		PrimaryMuscles:    []string{"quads"},
		SetLogs: []generated.SetLog{
			workingSet(se, 1, ip(5), fp(100), fp(7)),
			workingSet(se, 2, ip(5), fp(110), fp(9)), // heaviest → top set
			workingSet(se, 3, ip(3), fp(105), fp(8)),
		},
	}

	entry := mapHistoryRow(row)
	if entry.ID != se {
		t.Errorf("id: want %v, got %v", se, entry.ID)
	}
	if entry.Sets != 3 {
		t.Errorf("sets: want 3, got %d", entry.Sets)
	}
	if entry.TopLoadKg == nil || *entry.TopLoadKg != 110 {
		t.Errorf("top load: %v", entry.TopLoadKg)
	}
	if entry.Reps == nil || *entry.Reps != 5 {
		t.Errorf("top reps: %v", entry.Reps)
	}
	if entry.TopRpe == nil || *entry.TopRpe != 9 {
		t.Errorf("top rpe: %v", entry.TopRpe)
	}
}

func TestMapHistoryRow_ExcludesWarmupsAndSetsWithoutActuals(t *testing.T) {
	se := uuid.New()
	warmup := workingSet(se, 1, ip(10), fp(40), nil)
	warmup.SetType = "warmup"
	planned := workingSet(se, 3, nil, nil, nil) // working but never performed

	row := HistoryRow{
		SessionExerciseID: se,
		SetLogs: []generated.SetLog{
			warmup,
			workingSet(se, 2, ip(8), fp(80), fp(8)),
			planned,
		},
	}

	entry := mapHistoryRow(row)
	if entry.Sets != 1 {
		t.Errorf("sets: want 1 (only the performed working set), got %d", entry.Sets)
	}
	if entry.TopLoadKg == nil || *entry.TopLoadKg != 80 {
		t.Errorf("top load: %v", entry.TopLoadKg)
	}
}

func TestMapHistoryRow_TopByRepsWhenLoadsNil(t *testing.T) {
	se := uuid.New()
	row := HistoryRow{
		SessionExerciseID: se,
		SetLogs: []generated.SetLog{
			workingSet(se, 1, ip(8), nil, nil),
			workingSet(se, 2, ip(12), nil, nil), // more reps → top when loads tie
		},
	}
	entry := mapHistoryRow(row)
	if entry.Reps == nil || *entry.Reps != 12 {
		t.Errorf("top reps: %v", entry.Reps)
	}
	if entry.TopLoadKg != nil {
		t.Errorf("top load should be nil, got %v", entry.TopLoadKg)
	}
}

func TestMapHistoryRow_VideoSetIndexByPosition(t *testing.T) {
	se := uuid.New()
	s1 := workingSet(se, 1, ip(5), fp(100), nil)
	s2 := workingSet(se, 2, ip(5), fp(105), nil)
	s3 := workingSet(se, 3, ip(5), fp(110), nil)

	row := HistoryRow{
		SessionExerciseID: se,
		SetLogs:           []generated.SetLog{s1, s2, s3},
		Videos: []generated.SetVideo{
			{ID: uuid.New(), SetLogID: s3.ID, DurationSec: fp(9), Note: sp("last set")},
			{ID: uuid.New(), SetLogID: s1.ID},
		},
	}

	entry := mapHistoryRow(row)
	if len(entry.Videos) != 2 {
		t.Fatalf("want 2 videos, got %d", len(entry.Videos))
	}
	if entry.Videos[0].SetIndex != 0 || entry.Videos[1].SetIndex != 2 {
		t.Errorf("videos not in set order: %+v", entry.Videos)
	}
	if v := entry.Videos[1]; v.LoadKg == nil || *v.LoadKg != 110 || v.Reps == nil || *v.Reps != 5 {
		t.Errorf("filmed set actuals not carried: %+v", v)
	}
	byLog := map[uuid.UUID]HistoryVideo{s1.ID: entry.Videos[0], s3.ID: entry.Videos[1]}
	if byLog[s3.ID].SetIndex != 2 {
		t.Errorf("s3 video set index: want 2, got %d", byLog[s3.ID].SetIndex)
	}
	if byLog[s1.ID].SetIndex != 0 {
		t.Errorf("s1 video set index: want 0, got %d", byLog[s1.ID].SetIndex)
	}
	if byLog[s3.ID].Note == nil || *byLog[s3.ID].Note != "last set" {
		t.Errorf("note not carried: %v", byLog[s3.ID].Note)
	}
}

func TestMapHistoryRow_EmptySlicesNeverNil(t *testing.T) {
	row := HistoryRow{SessionExerciseID: uuid.New()}
	entry := mapHistoryRow(row)
	if entry.PrimaryMuscles == nil {
		t.Error("primary_muscles should be [] not nil")
	}
	if entry.Videos == nil {
		t.Error("videos should be [] not nil")
	}
	if entry.Sets != 0 || entry.Reps != nil || entry.TopLoadKg != nil {
		t.Errorf("empty aggregates: %+v", entry)
	}
}

func TestMapHistoryRows_PreservesOrder(t *testing.T) {
	a := HistoryRow{SessionExerciseID: uuid.New(), Exercise: "A"}
	b := HistoryRow{SessionExerciseID: uuid.New(), Exercise: "B"}
	out := mapHistoryRows([]HistoryRow{a, b})
	if len(out) != 2 || out[0].Exercise != "A" || out[1].Exercise != "B" {
		t.Errorf("order not preserved: %+v", out)
	}
}

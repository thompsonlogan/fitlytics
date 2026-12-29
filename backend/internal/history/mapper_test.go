package history

import (
	"testing"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func ptr[T any](v T) *T { return &v }

func set(reps *int32, load, rpe *float64) LoggedSet {
	return LoggedSet{SetLog: generated.SetLog{RepsActual: reps, ActualLoadKg: load, ActualRpe: rpe}}
}

func TestMapHistoryRow_TopSet(t *testing.T) {
	tests := []struct {
		name    string
		sets    []LoggedSet
		wantTop int
	}{
		{"heaviest wins", []LoggedSet{
			set(ptr(int32(5)), ptr(100.0), ptr(7.0)),
			set(ptr(int32(3)), ptr(110.0), ptr(9.0)),
			set(ptr(int32(5)), ptr(105.0), ptr(8.0)),
		}, 1},
		{"reps break a load tie", []LoggedSet{
			set(ptr(int32(8)), nil, nil),
			set(ptr(int32(12)), nil, nil),
		}, 1},
		{"RPE breaks a load and reps tie", []LoggedSet{
			set(nil, ptr(100.0), nil),
			set(nil, ptr(100.0), nil),
			set(nil, ptr(100.0), ptr(8.0)),
		}, 2},
		{"a completed set needs no actuals", []LoggedSet{set(nil, nil, nil)}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := mapHistoryRow(HistoryRow{Sets: tt.sets})
			top := tt.sets[tt.wantTop]
			if int(entry.Sets) != len(tt.sets) {
				t.Errorf("sets: want %d, got %d", len(tt.sets), entry.Sets)
			}
			if entry.Reps != top.RepsActual || entry.TopLoadKg != top.ActualLoadKg || entry.TopRpe != top.ActualRpe {
				t.Errorf("want top set %d, got %+v", tt.wantTop, entry)
			}
			if entry.Videos == nil {
				t.Error("videos must encode as [], not null")
			}
		})
	}
}

func TestMapHistoryRow_Videos(t *testing.T) {
	filmed := set(ptr(int32(5)), ptr(110.0), ptr(8.0))
	filmed.Sequence = 3 // its place among all of the exercise's sets
	filmed.Video = &generated.SetVideo{ID: uuid.New(), Note: ptr("last set")}

	entry := mapHistoryRow(HistoryRow{Sets: []LoggedSet{filmed}})
	if len(entry.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(entry.Videos))
	}
	want := HistoryVideo{
		ID: filmed.Video.ID, SetIndex: 2, Note: filmed.Video.Note,
		Reps: filmed.RepsActual, LoadKg: filmed.ActualLoadKg, Rpe: filmed.ActualRpe,
	}
	if entry.Videos[0] != want {
		t.Errorf("want %+v, got %+v", want, entry.Videos[0])
	}
}

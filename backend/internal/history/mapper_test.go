package history

import (
	"testing"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func ptr[T any](v T) *T { return &v }

func set(setType string, reps *int32, load, rpe *float64) LoggedSet {
	return LoggedSet{SetLog: generated.SetLog{SetType: setType, RepsActual: reps, ActualLoadKg: load, ActualRpe: rpe}}
}

func TestMapHistoryRow_TopSet(t *testing.T) {
	tests := []struct {
		name     string
		sets     []LoggedSet
		wantSets int32
		wantTop  int
	}{
		{"heaviest wins", []LoggedSet{
			set("working", ptr(int32(5)), ptr(100.0), ptr(7.0)),
			set("working", ptr(int32(3)), ptr(110.0), ptr(9.0)),
			set("working", ptr(int32(5)), ptr(105.0), ptr(8.0)),
		}, 3, 1},
		{"reps break a load tie", []LoggedSet{
			set("working", ptr(int32(8)), nil, nil),
			set("working", ptr(int32(12)), nil, nil),
		}, 2, 1},
		{"warm-ups and unperformed sets don't count", []LoggedSet{
			set("warmup", ptr(int32(10)), ptr(140.0), nil),
			set("working", ptr(int32(8)), ptr(80.0), ptr(8.0)),
			set("working", nil, nil, nil),
		}, 1, 1},
		{"amrap and drop sets count", []LoggedSet{
			set("drop", ptr(int32(12)), ptr(60.0), nil),
			set("amrap", ptr(int32(9)), ptr(90.0), ptr(10.0)),
		}, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := mapHistoryRow(HistoryRow{Sets: tt.sets})
			top := tt.sets[tt.wantTop]
			if entry.Sets != tt.wantSets {
				t.Errorf("sets: want %d, got %d", tt.wantSets, entry.Sets)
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
	filmed := set("working", ptr(int32(5)), ptr(110.0), ptr(8.0))
	filmed.Video = &generated.SetVideo{ID: uuid.New(), Note: ptr("last set")}

	entry := mapHistoryRow(HistoryRow{Sets: []LoggedSet{set("warmup", nil, nil, nil), filmed}})
	if len(entry.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(entry.Videos))
	}
	want := HistoryVideo{
		ID: filmed.Video.ID, SetIndex: 1, Note: filmed.Video.Note,
		Reps: filmed.RepsActual, LoadKg: filmed.ActualLoadKg, Rpe: filmed.ActualRpe,
	}
	if entry.Videos[0] != want {
		t.Errorf("want %+v, got %+v", want, entry.Videos[0])
	}
}

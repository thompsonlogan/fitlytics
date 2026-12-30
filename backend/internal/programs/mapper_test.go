package programs

import (
	"reflect"
	"slices"
	"testing"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func TestMapProgram(t *testing.T) {
	resp := mapProgram(fullProgram(), exerciseNames())

	if len(resp.Blocks) != 1 || len(resp.Blocks[0].Weeks) != 2 || len(resp.Blocks[0].Weeks[0].Days) != 2 {
		t.Fatalf("tree shape: %+v", resp)
	}
	weeks := resp.Blocks[0].Weeks
	training, rest := weeks[0].Days[0], weeks[0].Days[1]

	if weeks[1].Days == nil || rest.Exercises == nil || training.Exercises[2].Groups == nil {
		t.Error("empty children must encode as [], not null")
	}
	if !rest.IsRestDay {
		t.Error("day 2 should be a rest day")
	}
	if got := training.Exercises[0].ExerciseName; got != "Competition Squat" {
		t.Errorf("exercise name: got %q", got)
	}
	if got := training.Exercises[2].ExerciseName; got != "" {
		t.Errorf("unknown exercise name: want empty, got %q", got)
	}

	want := ProgramSetResponse{
		ID: fixedID("ps:1"), Sequence: 1, SetType: "working",
		RepsMin: ptr[int32](3), RepsMax: ptr[int32](5), IntensityText: ptr("285lb"),
		PrescribedLoadKg: ptr(129.27), PrescribedLoadModifier: "absolute", CapLoadKg: ptr(129.27), PrescribedRpe: ptr(5.0),
	}
	if got := training.Exercises[0].Groups[0].Sets[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("set: want %+v, got %+v", want, got)
	}
}

func TestMapProgramSummaries_BlockRangesSkipEmptyBlocks(t *testing.T) {
	a, empty, b := fixedID("block:a"), fixedID("block:empty"), fixedID("block:b")
	out := mapProgramSummaries([]generated.Program{{
		Blocks: []generated.ProgramBlock{{ID: a, Sequence: 1}, {ID: empty, Sequence: 2}, {ID: b, Sequence: 3}},
		Weeks: []generated.ProgramWeek{
			{ProgramBlockID: a, Sequence: 1},
			{ProgramBlockID: a, Sequence: 2},
			{ProgramBlockID: b, Sequence: 3},
		},
	}})
	want := []ProgramBlockRangeResponse{{WeekStart: 1, WeekEnd: 2}, {WeekStart: 3, WeekEnd: 3}}
	if !slices.Equal(out[0].Blocks, want) {
		t.Errorf("want %+v, got %+v", want, out[0].Blocks)
	}
}

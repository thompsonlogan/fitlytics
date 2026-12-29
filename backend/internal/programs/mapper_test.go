package programs

import (
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

// ─── collectExerciseIDs ─────────────────────────────────────────────────────

func TestCollectExerciseIDs(t *testing.T) {
	t.Run("empty program returns empty slice", func(t *testing.T) {
		got := collectExerciseIDs(&generated.Program{})
		if len(got) != 0 {
			t.Fatalf("want empty slice, got %v", got)
		}
	})

	t.Run("dedupes ids that appear in multiple exercises", func(t *testing.T) {
		got := collectExerciseIDs(fullProgram())

		expected := map[uuid.UUID]bool{
			fixedID("ex:squat"): true,
			fixedID("ex:bench"): true,
		}

		if len(got) != len(expected) {
			t.Fatalf("expected %d distinct ids, got %d: %v", len(expected), len(got), got)
		}
		for _, id := range got {
			if !expected[id] {
				t.Errorf("unexpected id %s", id)
			}
		}
	})
}

// ─── mapProgram (top-level integration of all mappers) ──────────────────────

func TestMapProgram_StructurePreserved(t *testing.T) {
	program := fullProgram()
	names := exerciseNames()

	resp := mapProgram(program, names)

	// Top-level scalars
	if resp.ID != program.ID {
		t.Errorf("ID: want %v, got %v", program.ID, resp.ID)
	}
	if resp.Name != program.Name {
		t.Errorf("Name: want %q, got %q", program.Name, resp.Name)
	}
	if !reflect.DeepEqual(resp.Description, program.Description) {
		t.Errorf("Description: want %v, got %v", program.Description, resp.Description)
	}
	if !resp.CreatedAt.Equal(program.CreatedAt) {
		t.Errorf("CreatedAt: want %v, got %v", program.CreatedAt, resp.CreatedAt)
	}

	// Tree shape: one block wrapping all the weeks.
	if len(resp.Blocks) != len(program.Blocks) {
		t.Fatalf("blocks: want %d, got %d", len(program.Blocks), len(resp.Blocks))
	}
	block := resp.Blocks[0]
	if block.Sequence != 1 {
		t.Errorf("block 1 sequence: want 1, got %d", block.Sequence)
	}
	if len(block.Weeks) != len(program.Weeks) {
		t.Fatalf("weeks: want %d, got %d", len(program.Weeks), len(block.Weeks))
	}

	// Week 1 fully populated → assert recursive shape.
	w1 := block.Weeks[0]
	if w1.Sequence != 1 {
		t.Errorf("week 1 sequence: want 1, got %d", w1.Sequence)
	}
	if len(w1.Days) != 2 {
		t.Fatalf("week 1 days: want 2, got %d", len(w1.Days))
	}

	// Week 2 has no days → assert empty (not nil) slice so JSON renders [].
	w2 := block.Weeks[1]
	if w2.Days == nil {
		t.Errorf("week 2 Days should be non-nil empty slice for JSON [] rendering")
	}
	if len(w2.Days) != 0 {
		t.Errorf("week 2 days: want 0, got %d", len(w2.Days))
	}
}

func TestMapProgram_ExerciseNameLookup(t *testing.T) {
	resp := mapProgram(fullProgram(), exerciseNames())

	// Day 1 → exercise 1 should resolve to "Competition Squat" via the map.
	day1 := resp.Blocks[0].Weeks[0].Days[0]
	if day1.Exercises[0].ExerciseName != "Competition Squat" {
		t.Errorf("ex[0] name: want %q, got %q", "Competition Squat", day1.Exercises[0].ExerciseName)
	}

	// Day 1 → exercise 3 references benchID, which is intentionally absent
	// from the names map. mapExercise should fall back to "".
	if day1.Exercises[2].ExerciseName != "" {
		t.Errorf("missing-name fallback: want \"\", got %q", day1.Exercises[2].ExerciseName)
	}
}

// ─── mapWeek / mapDay / mapExercise / mapSetTarget (focused branch coverage) ─

func TestMapWeek_NoDays(t *testing.T) {
	w := generated.ProgramWeek{ID: fixedID("w"), Sequence: 1, Name: strPtr("W1")}
	out := mapWeek(w, nil)
	if out.ID != w.ID || out.Sequence != 1 || *out.Name != "W1" {
		t.Errorf("scalar copy failed: %+v", out)
	}
	if out.Days == nil || len(out.Days) != 0 {
		t.Errorf("Days should be empty non-nil, got %v", out.Days)
	}
}

func TestMapDay_RestDayWithNoExercises(t *testing.T) {
	d := generated.ProgramDay{
		ID:        fixedID("d"),
		Sequence:  2,
		Name:      "Rest",
		Tag:       strPtr("OFF"),
		IsRestDay: true,
	}
	out := mapDay(d, nil)

	if !out.IsRestDay {
		t.Error("IsRestDay should be true")
	}
	if out.Tag == nil || *out.Tag != "OFF" {
		t.Errorf("Tag: %v", out.Tag)
	}
	if out.Exercises == nil || len(out.Exercises) != 0 {
		t.Errorf("Exercises should be empty non-nil, got %v", out.Exercises)
	}
}

func TestMapExercise_AllFieldsAndEmptyGroups(t *testing.T) {
	exID := fixedID("ex")
	e := generated.ProgramExercise{
		ID:          fixedID("pe"),
		Sequence:    1,
		ExerciseID:  exID,
		SubText:     strPtr("Belt"),
		RestSeconds: ptr[int32](90),
		Groups:      nil,
	}
	names := map[uuid.UUID]string{exID: "Squat"}
	out := mapExercise(e, names)

	if out.ExerciseName != "Squat" {
		t.Errorf("ExerciseName: want Squat, got %q", out.ExerciseName)
	}
	if out.SubText == nil || *out.SubText != "Belt" {
		t.Errorf("SubText: %v", out.SubText)
	}
	if out.RestSeconds == nil || *out.RestSeconds != 90 {
		t.Errorf("RestSeconds: %v", out.RestSeconds)
	}
	if out.Groups == nil || len(out.Groups) != 0 {
		t.Errorf("Groups should be empty non-nil, got %v", out.Groups)
	}
}

// ─── mapProgramSummaries ────────────────────────────────────────────────────

func TestMapProgramSummaries(t *testing.T) {
	t.Run("nil input returns empty non-nil slice (JSON [])", func(t *testing.T) {
		out := mapProgramSummaries(nil)
		if out == nil {
			t.Fatal("returned slice must be non-nil so JSON renders []")
		}
		if len(out) != 0 {
			t.Errorf("expected empty slice, got %d entries", len(out))
		}
	})

	t.Run("copies all scalar fields and preserves order", func(t *testing.T) {
		p1 := generated.Program{
			ID:          fixedID("program:a"),
			Name:        "A",
			Description: ptr("first"),
			CreatedAt:   builtAt,
			UpdatedAt:   builtAt,
		}
		p2 := generated.Program{
			ID:        fixedID("program:b"),
			Name:      "B",
			CreatedAt: builtAt,
			UpdatedAt: builtAt,
		}

		out := mapProgramSummaries([]generated.Program{p1, p2})

		if len(out) != 2 {
			t.Fatalf("len: want 2, got %d", len(out))
		}
		if out[0].ID != p1.ID || out[0].Name != "A" || *out[0].Description != "first" {
			t.Errorf("p1 not copied: %+v", out[0])
		}
		// Nil Description on input must round-trip as nil pointer.
		if out[1].Description != nil {
			t.Errorf("p2 Description should be nil, got %v", out[1].Description)
		}
		if !out[0].CreatedAt.Equal(builtAt) {
			t.Errorf("CreatedAt not preserved: %v", out[0].CreatedAt)
		}
	})

	t.Run("gives each block its week range and drops empty blocks", func(t *testing.T) {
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
	})
}

func TestMapSet_AllScalarFieldsCopied(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		in := generated.ProgramSet{
			ID:                     fixedID("ps"),
			Sequence:               2,
			SetType:                "amrap",
			RepsMin:                ptr[int32](5),
			RepsMax:                ptr[int32](8),
			IntensityText:          strPtr("RPE 8"),
			PrescribedLoadKg:       ptr(100.5),
			PrescribedLoadModifier: "bodyweight_plus",
			CapLoadKg:              ptr(110.0),
			PrescribedRpe:          ptr(8.0),
		}
		got := mapSet(in)

		if got.ID != in.ID || got.Sequence != 2 || got.SetType != "amrap" {
			t.Errorf("scalar fields not copied: %+v", got)
		}
		if *got.RepsMin != 5 || *got.RepsMax != 8 {
			t.Errorf("rep range not copied: min=%v max=%v", got.RepsMin, got.RepsMax)
		}
		if *got.IntensityText != "RPE 8" {
			t.Errorf("intensity text: %v", got.IntensityText)
		}
		if *got.PrescribedLoadKg != 100.5 || got.PrescribedLoadModifier != "bodyweight_plus" {
			t.Errorf("load fields: %+v", got)
		}
		if *got.CapLoadKg != 110.0 || *got.PrescribedRpe != 8.0 {
			t.Errorf("cap/rpe: %+v", got)
		}
	})

	t.Run("all nullable fields nil", func(t *testing.T) {
		in := generated.ProgramSet{
			ID:                     fixedID("ps-empty"),
			Sequence:               1,
			SetType:                "working",
			PrescribedLoadModifier: "absolute",
		}
		got := mapSet(in)
		if got.RepsMin != nil || got.RepsMax != nil ||
			got.IntensityText != nil || got.PrescribedLoadKg != nil ||
			got.CapLoadKg != nil || got.PrescribedRpe != nil {
			t.Errorf("expected all pointer fields nil, got %+v", got)
		}
	})
}

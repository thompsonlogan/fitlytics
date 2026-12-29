package history

import "cmp"

func mapHistoryRow(row HistoryRow) HistoryEntry {
	entry := HistoryEntry{
		ID:          row.ID,
		SessionID:   row.SessionID,
		Date:        row.StartedAt,
		SessionName: row.DayNameSnapshot,
		Exercise:    row.ExerciseNameSnapshot,
		Sets:        int32(len(row.Sets)),
		Videos:      []HistoryVideo{},
	}

	var top *LoggedSet
	for i := range row.Sets {
		s := &row.Sets[i]
		if s.Video != nil {
			entry.Videos = append(entry.Videos, HistoryVideo{
				ID:       s.Video.ID,
				SetIndex: s.Sequence - 1,
				Reps:     s.RepsActual,
				LoadKg:   s.ActualLoadKg,
				Rpe:      s.ActualRpe,
				Note:     s.Video.Note,
			})
		}
		if top == nil || heavier(s, top) {
			top = s
		}
	}
	if top != nil {
		entry.Reps = top.RepsActual
		entry.TopLoadKg = top.ActualLoadKg
		entry.TopRpe = top.ActualRpe
	}
	return entry
}

// heavier compares by load, then reps, then RPE; a missing value ranks lowest.
// RPE matters because Today records it on only the last set of a block.
func heavier(a, b *LoggedSet) bool {
	return cmp.Or(
		compareOptional(a.ActualLoadKg, b.ActualLoadKg),
		compareOptional(a.RepsActual, b.RepsActual),
		compareOptional(a.ActualRpe, b.ActualRpe),
	) > 0
}

func compareOptional[T cmp.Ordered](a, b *T) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Compare(*a, *b)
}

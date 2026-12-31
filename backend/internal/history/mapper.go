package history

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
		// >= so the last of equal sets wins: Today records RPE only on that one.
		if top == nil || load(s) >= load(top) {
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

func load(s *LoggedSet) float64 {
	if s.ActualLoadKg == nil {
		return 0
	}
	return *s.ActualLoadKg
}

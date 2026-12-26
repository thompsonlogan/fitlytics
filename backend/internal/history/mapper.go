package history

import (
	"cmp"
	"slices"

	"github.com/google/uuid"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
)

func mapHistoryRows(rows []HistoryRow) []HistoryEntry {
	out := make([]HistoryEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapHistoryRow(row))
	}
	return out
}

func mapHistoryRow(row HistoryRow) HistoryEntry {
	entry := HistoryEntry{
		ID:             row.SessionExerciseID,
		SessionID:      row.SessionID,
		Date:           row.Date,
		SessionName:    row.SessionName,
		ProgramName:    row.ProgramName,
		Exercise:       row.Exercise,
		PrimaryMuscles: row.PrimaryMuscles,
		Videos:         make([]HistoryVideo, 0, len(row.Videos)),
	}
	if entry.PrimaryMuscles == nil {
		entry.PrimaryMuscles = []string{}
	}

	var top *generated.SetLog
	for i := range row.SetLogs {
		l := &row.SetLogs[i]
		if l.SetType != "working" || !hasActuals(l) {
			continue
		}
		entry.Sets++
		if top == nil || heavier(l, top) {
			top = l
		}
	}
	if top != nil {
		entry.Reps = top.RepsActual
		entry.TopLoadKg = top.ActualLoadKg
		entry.TopRpe = top.ActualRpe
	}

	indexByLog := make(map[uuid.UUID]int32, len(row.SetLogs))
	for i := range row.SetLogs {
		indexByLog[row.SetLogs[i].ID] = int32(i)
	}
	for _, v := range row.Videos {
		idx, ok := indexByLog[v.SetLogID]
		if !ok {
			continue
		}
		set := row.SetLogs[idx]
		entry.Videos = append(entry.Videos, HistoryVideo{
			ID:          v.ID,
			SetIndex:    idx,
			Reps:        set.RepsActual,
			LoadKg:      set.ActualLoadKg,
			Rpe:         set.ActualRpe,
			DurationSec: v.DurationSec,
			Note:        v.Note,
		})
	}
	slices.SortFunc(entry.Videos, func(a, b HistoryVideo) int {
		return cmp.Compare(a.SetIndex, b.SetIndex)
	})

	return entry
}

func hasActuals(l *generated.SetLog) bool {
	return l.RepsActual != nil || l.ActualLoadKg != nil
}

func heavier(a, b *generated.SetLog) bool {
	al, bl := f(a.ActualLoadKg), f(b.ActualLoadKg)
	if al != bl {
		return al > bl
	}
	return i(a.RepsActual) > i(b.RepsActual)
}

func f(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}

func i(p *int32) int32 {
	if p == nil {
		return -1
	}
	return *p
}

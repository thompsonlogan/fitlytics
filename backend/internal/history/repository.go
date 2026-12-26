package history

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
)

var ErrInvalidMuscle = errors.New("invalid muscle filter")

// isInvalidEnumInput reports whether err is Postgres' invalid-enum-input error
// (SQLSTATE 22P02), raised by the ARRAY[?]::muscle[] cast on an unknown value.
func isInvalidEnumInput(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgerrcode.InvalidTextRepresentation
}

// likeEscaper makes a search term match literally inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type HistoryRow struct {
	SessionExerciseID uuid.UUID
	SessionID         uuid.UUID
	Date              time.Time
	ProgramName       *string
	SessionName       *string
	Exercise          string
	PrimaryMuscles    []string
	SetLogs           []generated.SetLog
	Videos            []generated.SetVideo
}

type Repository interface {
	List(ctx context.Context, ownerUserID uuid.UUID, p ListParams) ([]HistoryRow, int64, error)
}

type repository struct {
	q *query.Query
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{q: query.Use(db)}
}

type scanRow struct {
	ID                   uuid.UUID
	SessionID            uuid.UUID
	StartedAt            time.Time
	ProgramNameSnapshot  *string
	DayNameSnapshot      *string
	ExerciseNameSnapshot string
	PrimaryMuscles       pq.StringArray `gorm:"type:muscle[]"`
}

// primaryMusclesContain expresses the Postgres array-containment predicate
// `<col> @> ARRAY[value]::muscle[]`. gorm/gen has no typed operator for array
// columns, so this is the single place that operator is defined; callers pass
// the result into the typed .Where() chain like any other condition. col is
// rendered as its qualified column reference (not a bind), value as a bind.
func primaryMusclesContain(col field.Field, value string) field.Expr {
	return field.NewUnsafeFieldRaw("? @> ARRAY[?]::muscle[]", col.RawExpr(), value)
}

func (r *repository) baseConditions(ctx context.Context, ownerUserID uuid.UUID, p ListParams) []gen.Condition {
	se := r.q.SessionExercise
	ss := r.q.Session
	e := r.q.Exercise
	sl := r.q.SetLog
	sv := r.q.SetVideo

	// session_exercises with at least one performed working set.
	loggedSub := sl.WithContext(ctx).
		Where(sl.SetType.Eq("working")).
		Where(field.Or(sl.RepsActual.IsNotNull(), sl.ActualLoadKg.IsNotNull())).
		Select(sl.SessionExerciseID)

	conds := []gen.Condition{
		ss.UserID.Eq(ownerUserID),
		ss.DeletedAt.IsNull(),
		e.DeletedAt.IsNull(),
		ss.State.Neq("planned"),
		se.Columns(se.ID).In(loggedSub),
	}

	if p.Query != "" {
		conds = append(conds, se.ExerciseNameSnapshot.Lower().Like("%"+likeEscaper.Replace(strings.ToLower(p.Query))+"%"))
	}
	if p.Muscle != "" {
		conds = append(conds, primaryMusclesContain(e.PrimaryMuscles, p.Muscle))
	}
	if p.Filmed {
		// session_exercises with at least one ready (non-deleted) set video.
		filmedSub := sl.WithContext(ctx).
			Join(&generated.SetVideo{}, sv.SetLogID.EqCol(sl.ID)).
			Where(sv.Status.Eq("ready"), sv.DeletedAt.IsNull()).
			Select(sl.SessionExerciseID)
		conds = append(conds, se.Columns(se.ID).In(filmedSub))
	}
	if p.From != nil {
		conds = append(conds, ss.StartedAt.Gte(*p.From))
	}
	if p.To != nil {
		conds = append(conds, ss.StartedAt.Lte(*p.To))
	}
	return conds
}

func (r *repository) orderExprs(p ListParams) []field.Expr {
	se := r.q.SessionExercise
	ss := r.q.Session
	sl := r.q.SetLog
	asc := p.Order == "asc"

	switch p.OrderBy {
	case "weight":
		m := sl.ActualLoadKg.Max()
		// false sorts before true, so entries with no load come last either way.
		noLoad := m.IsNull()
		if asc {
			return []field.Expr{noLoad, m.Asc(), se.ID.Asc()}
		}
		return []field.Expr{noLoad, m.Desc(), se.ID.Desc()}
	case "exercise":
		if asc {
			return []field.Expr{se.ExerciseNameSnapshot.Asc(), se.ID.Asc()}
		}
		return []field.Expr{se.ExerciseNameSnapshot.Desc(), se.ID.Desc()}
	default: // date
		if asc {
			return []field.Expr{ss.StartedAt.Asc(), se.ID.Asc()}
		}
		return []field.Expr{ss.StartedAt.Desc(), se.ID.Desc()}
	}
}

func (r *repository) List(ctx context.Context, ownerUserID uuid.UUID, p ListParams) ([]HistoryRow, int64, error) {
	se := r.q.SessionExercise
	ss := r.q.Session
	e := r.q.Exercise
	sl := r.q.SetLog
	sv := r.q.SetVideo

	conds := r.baseConditions(ctx, ownerUserID, p)

	total, err := se.WithContext(ctx).
		Join(&generated.Session{}, ss.ID.EqCol(se.SessionID)).
		Join(&generated.Exercise{}, e.ID.EqCol(se.ExerciseID)).
		Where(conds...).
		Count()
	if err != nil {
		if isInvalidEnumInput(err) {
			return nil, 0, ErrInvalidMuscle
		}
		return nil, 0, fmt.Errorf("count history: %w", err)
	}

	page := se.WithContext(ctx).
		Join(&generated.Session{}, ss.ID.EqCol(se.SessionID)).
		Join(&generated.Exercise{}, e.ID.EqCol(se.ExerciseID)).
		Where(conds...)

	// Sorting by top set load needs the aggregate in scope: left-join the
	// working sets and group so MAX(actual_load_kg) is orderable per exercise.
	if p.OrderBy == "weight" {
		page = page.
			LeftJoin(&generated.SetLog{}, sl.SessionExerciseID.EqCol(se.ID), sl.DeletedAt.IsNull(), sl.SetType.Eq("working")).
			Group(se.ID, se.SessionID, ss.StartedAt, ss.ProgramNameSnapshot, ss.DayNameSnapshot, se.ExerciseNameSnapshot, e.PrimaryMuscles)
	}

	var scanned []scanRow
	err = page.
		Select(se.ID, se.SessionID, ss.StartedAt, ss.ProgramNameSnapshot, ss.DayNameSnapshot, se.ExerciseNameSnapshot, e.PrimaryMuscles).
		Order(r.orderExprs(p)...).
		Limit(int(p.Limit)).
		Offset(int(p.Offset)).
		Scan(&scanned)
	if err != nil {
		if isInvalidEnumInput(err) {
			return nil, 0, ErrInvalidMuscle
		}
		return nil, 0, fmt.Errorf("list history: %w", err)
	}

	rows := make([]HistoryRow, len(scanned))
	rowByID := make(map[uuid.UUID]*HistoryRow, len(scanned))
	seVals := make([]driver.Valuer, len(scanned))
	for i, s := range scanned {
		rows[i] = HistoryRow{
			SessionExerciseID: s.ID,
			SessionID:         s.SessionID,
			Date:              s.StartedAt,
			ProgramName:       s.ProgramNameSnapshot,
			SessionName:       s.DayNameSnapshot,
			Exercise:          s.ExerciseNameSnapshot,
			PrimaryMuscles:    []string(s.PrimaryMuscles),
		}
		rowByID[s.ID] = &rows[i]
		seVals[i] = s.ID
	}

	if len(seVals) == 0 {
		return rows, total, nil
	}

	// Non-deleted set logs for the page, ordered so each row's SetLogs land in
	// set order — the mapper indexes videos by their position in this slice.
	logs, err := sl.WithContext(ctx).
		Where(sl.SessionExerciseID.In(seVals...)).
		Order(sl.SessionExerciseID, sl.Sequence).
		Find()
	if err != nil {
		return nil, 0, fmt.Errorf("list history set logs: %w", err)
	}

	logSE := make(map[uuid.UUID]uuid.UUID, len(logs))
	logVals := make([]driver.Valuer, 0, len(logs))
	for _, l := range logs {
		if hr, ok := rowByID[l.SessionExerciseID]; ok {
			hr.SetLogs = append(hr.SetLogs, *l)
		}
		logSE[l.ID] = l.SessionExerciseID
		logVals = append(logVals, l.ID)
	}

	if len(logVals) == 0 {
		return rows, total, nil
	}

	vids, err := sv.WithContext(ctx).
		Where(sv.SetLogID.In(logVals...), sv.Status.Eq("ready")).
		Find()
	if err != nil {
		return nil, 0, fmt.Errorf("list history videos: %w", err)
	}
	for _, v := range vids {
		seID, ok := logSE[v.SetLogID]
		if !ok {
			continue
		}
		if hr, ok := rowByID[seID]; ok {
			hr.Videos = append(hr.Videos, *v)
		}
	}

	return rows, total, nil
}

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
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/thompsonlogan/fitlytics/backend/internal/models"
	"github.com/thompsonlogan/fitlytics/backend/internal/models/generated"
	"github.com/thompsonlogan/fitlytics/backend/internal/query"
)

var ErrInvalidMuscle = errors.New("invalid muscle filter")

// likeEscaper makes a search term match literally inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type LoggedSet struct {
	generated.SetLog
	Video *generated.SetVideo
}

type HistoryRow struct {
	ID                   uuid.UUID
	SessionID            uuid.UUID
	StartedAt            time.Time
	DayNameSnapshot      *string
	ExerciseNameSnapshot string
	Sets                 []LoggedSet `gorm:"-"` // performed sets only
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

// performedSet is the one definition of a set that counts as training: not a
// warm-up, not skipped, and either completed or logged with an actual value.
// Filtering, sorting, aggregation and videos all go through it.
func (r *repository) performedSet() field.Expr {
	sl := r.q.SetLog
	return field.And(
		sl.SetType.Neq(models.SetTypeWarmup),
		sl.State.Neq(models.SetLogSkipped),
		field.Or(
			sl.State.Eq(models.SetLogCompleted),
			sl.RepsActual.IsNotNull(),
			sl.ActualLoadKg.IsNotNull(),
			sl.ActualRpe.IsNotNull(),
		),
	)
}

func (r *repository) conditions(ctx context.Context, ownerUserID uuid.UUID, p ListParams) []gen.Condition {
	se := r.q.SessionExercise
	ss := r.q.Session
	e := r.q.Exercise
	sl := r.q.SetLog
	sv := r.q.SetVideo

	performed := sl.WithContext(ctx).
		Where(r.performedSet()).
		Select(sl.SessionExerciseID)

	conds := []gen.Condition{
		ss.UserID.Eq(ownerUserID),
		ss.DeletedAt.IsNull(),
		ss.State.Neq(models.SessionPlanned),
		se.Columns(se.ID).In(performed),
	}

	if p.Search != "" {
		conds = append(conds, se.ExerciseNameSnapshot.Lower().Like("%"+likeEscaper.Replace(strings.ToLower(p.Search))+"%"))
	}
	if p.Muscle != "" {
		// gen has no array operators. Unscoped: deleting an exercise must not
		// hide the lifts already logged with it.
		trains := e.WithContext(ctx).Unscoped().
			Where(field.NewUnsafeFieldRaw("? @> ARRAY[?]::muscle[]", e.PrimaryMuscles.RawExpr(), p.Muscle)).
			Select(e.ID)
		conds = append(conds, se.Columns(se.ExerciseID).In(trains))
	}
	if p.Filmed {
		filmed := sl.WithContext(ctx).
			Join(&generated.SetVideo{}, sv.SetLogID.EqCol(sl.ID)).
			Where(r.performedSet(), sv.Status.Eq(models.VideoReady), sv.DeletedAt.IsNull()).
			Select(sl.SessionExerciseID)
		conds = append(conds, se.Columns(se.ID).In(filmed))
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

	dir := field.OrderExpr.Desc
	if p.Order == models.SortAsc {
		dir = field.OrderExpr.Asc
	}

	switch p.OrderBy {
	case OrderByWeight:
		load := r.q.SetLog.ActualLoadKg.Max()
		// IS NULL first, so entries with no load come last in both directions.
		return []field.Expr{load.IsNull(), dir(load), dir(se.ID)}
	case OrderByExercise:
		return []field.Expr{dir(se.ExerciseNameSnapshot), dir(se.ID)}
	default:
		return []field.Expr{dir(r.q.Session.StartedAt), dir(se.ID)}
	}
}

func (r *repository) List(ctx context.Context, ownerUserID uuid.UUID, p ListParams) ([]HistoryRow, int64, error) {
	se := r.q.SessionExercise
	ss := r.q.Session
	sl := r.q.SetLog

	matching := se.WithContext(ctx).
		Join(&generated.Session{}, ss.ID.EqCol(se.SessionID)).
		Where(r.conditions(ctx, ownerUserID, p)...).
		Session(&gorm.Session{})

	total, err := matching.Count()
	if err != nil {
		// The muscle enum lives only in the DB, which rejects unknown values.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.InvalidTextRepresentation {
			return nil, 0, ErrInvalidMuscle
		}
		return nil, 0, fmt.Errorf("count history: %w", err)
	}

	columns := []field.Expr{se.ID, se.SessionID, ss.StartedAt, ss.DayNameSnapshot, se.ExerciseNameSnapshot}
	page := matching.Select(columns...)
	if p.OrderBy == OrderByWeight {
		page = page.
			LeftJoin(&generated.SetLog{}, sl.SessionExerciseID.EqCol(se.ID), sl.DeletedAt.IsNull(), r.performedSet()).
			Group(columns...)
	}

	var rows []HistoryRow
	err = page.
		Order(r.orderExprs(p)...).
		Limit(int(p.Limit)).
		Offset(int(p.Offset)).
		Scan(&rows)
	if err != nil {
		return nil, 0, fmt.Errorf("list history: %w", err)
	}
	if len(rows) == 0 {
		return rows, total, nil
	}

	if err := r.attachSets(ctx, rows); err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

func (r *repository) attachSets(ctx context.Context, rows []HistoryRow) error {
	sl := r.q.SetLog
	sv := r.q.SetVideo

	rowByID := make(map[uuid.UUID]*HistoryRow, len(rows))
	rowIDs := make([]driver.Valuer, len(rows))
	for i := range rows {
		rowByID[rows[i].ID] = &rows[i]
		rowIDs[i] = rows[i].ID
	}

	logs, err := sl.WithContext(ctx).
		Where(sl.SessionExerciseID.In(rowIDs...), r.performedSet()).
		Order(sl.Sequence).
		Find()
	if err != nil {
		return fmt.Errorf("list history set logs: %w", err)
	}

	logIDs := make([]driver.Valuer, len(logs))
	for i, l := range logs {
		logIDs[i] = l.ID
	}
	videos, err := sv.WithContext(ctx).
		Where(sv.SetLogID.In(logIDs...), sv.Status.Eq(models.VideoReady)).
		Find()
	if err != nil {
		return fmt.Errorf("list history videos: %w", err)
	}

	videoByLog := make(map[uuid.UUID]*generated.SetVideo, len(videos))
	for _, v := range videos {
		videoByLog[v.SetLogID] = v
	}
	for _, l := range logs {
		row := rowByID[l.SessionExerciseID]
		row.Sets = append(row.Sets, LoggedSet{SetLog: *l, Video: videoByLog[l.ID]})
	}
	return nil
}

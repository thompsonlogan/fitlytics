-- fitlytics — GIN index for primary-muscle containment (V4)
--
-- The History view filters exercises by primary muscle, which compiles to a
-- Postgres array-containment predicate:
--
--     exercises.primary_muscles @> ARRAY[?]::muscle[]
--
-- A B-tree can't answer containment, so without this index the predicate is a
-- sequential scan of exercises. A GIN index over the muscle[] column makes `@>`
-- (and `<@` / `&&`) index-backed.
--
-- Note: a later migration may normalize exercise↔muscle into a junction table
-- (exercise_muscles), at which point this index and the array column can be
-- retired. Until then this keeps the array-based filter honest.
-- ─────────────────────────────────────────────────────────────────────────────

set search_path to fitlytics, public;

create index if not exists exercises_primary_muscles_gin
  on exercises using gin (primary_muscles);

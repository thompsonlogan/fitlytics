# 032 — History view (athlete training log)

Status: DONE · Priority: P2 · Effort: L

## Workflow & review governance (READ FIRST)

This is a feature build, executed as a sequence of small, independently
reviewable steps.

- **Branch**: all work lands on the feature branch `feat/history-view` (already
  created off `master`). Never commit to `master`.
- **Review gate on every step**: each numbered step below is a self-contained
  unit of work. After finishing a step, **STOP** and present the diff for the
  operator to review. **Do not `git commit` anything until the operator has
  reviewed that step and explicitly approves the commit.** No exceptions — no
  batching several steps into one commit without sign-off, no "commit and move
  on."
- One commit per approved step (or as the operator directs), commit message
  scoped to that step. No pushing unless asked.
- If a step turns out bigger than expected, split it and re-confirm before
  continuing.
- Honor CLAUDE.md conventions throughout (layered backend, no `useEffect` for
  derived state, Tailwind-only styling, one named component per file, terse
  comments, database-first codegen).

Suggested step → commit order: 1 → 2 → 3 → 4 → 5 → 6 → 7 → 8. Steps 1–3 are
backend (each compiles + tests green on its own); 4 is codegen; 5–8 are
frontend.

---

## Context

The **History** view (athlete training log) is designed in Claude Design but not
built. The nav item and route already exist as stubs:

- [`nav-items.ts`](../frontend/src/components/workout/nav-items.ts) — `History → /history`
- [`router.tsx`](../frontend/src/router.tsx) — `historyRoute` renders `NotFoundPage`

The design (`History.jsx`, `History Mobile.jsx`, `history.css`, `history-data.js`)
specifies a read-only log of every past lift: a table (desktop) / card list
(mobile) of one row per logged exercise-performance — weight / reps / sets / RPE —
with a per-set **video review** dialog, plus **search**, **muscle filter**,
**date range**, **filmed-only**, **sort**, and **paging**.

No cross-session read endpoint exists today; the Sessions API is scoped to the
*current* session for one program-day
([`sessions/repository.go`](../backend/internal/sessions/repository.go)). But all
the data the log needs already lives in `sessions → session_exercises → set_logs`
(+ `set_videos`), snapshotted at log time, joined to `exercises` for muscles.

### Decisions locked with the operator
1. **Full-stack**: add a real backend read endpoint; no mock.
2. **Filter by primary muscle**: drop the design's `All/Legs/Push/Pull` chips;
   filter over the real `muscle` enum (`exercises.primary_muscles`).
3. **Server-side pagination**: paging — *and therefore filtering + sorting* —
   move to the server as query params. The design's client-side `useMemo`
   filter/sort is **not** reused; the visual shell/markup/CSS is.
4. **Typed DAO, no raw SQL**: the `history` repository uses the gorm-gen
   type-safe query API only (joins, subquery `IN`, `Lower().Like()`,
   `ActualLoadKg.Max()`), matching every other repository. This required
   bumping `gorm.io/gen` **v0.3.27 → v0.3.29** (adds `.Max()`/`.Min()`;
   verified a no-regen, all-tests-green bump).
5. **Muscle array filter**: the one operation gen has no typed operator for is
   Postgres array containment (`primary_muscles @> ARRAY[?]::muscle[]`). It is
   isolated in a single named helper (`primaryMusclesContain`, built on gen's
   `field.NewUnsafeFieldRaw` — column rendered as a qualified ref, value bound)
   and backed by a **GIN index** (`V4__004_exercise_muscles_gin.sql`) so the
   predicate is index-backed, not a seq scan. The longer-term normalization
   (an `exercise_muscles` junction table) is a follow-up **after** this feature
   — see Out of scope.

---

## Backend — new `history` read slice

New package `backend/internal/history/`, mirroring `internal/sessions` layering
(dto → mapper → repository → service → handler, each with `_test.go`). The
endpoint is **owner-scoped**: the athlete's own log, authed with
`auth.MustPrincipal(c)` and filtered to `principal.User.ID` (no coach path in v1,
so no `programRead`/`sessionRead` middleware needed).

### Step 1 — dto + mapper + repository (with tests)

`history/dto.go` — response shaped to the design's row + video needs:

```go
type HistoryPage struct {
    Entries []HistoryEntry `json:"entries"`
    Total   int64          `json:"total"`   // for "N–M of TOTAL" + page count
    Limit   int32          `json:"limit"`
    Offset  int32          `json:"offset"`
}
type HistoryEntry struct {
    ID             uuid.UUID      `json:"id"`             // session_exercise id
    Date           time.Time      `json:"date"`           // session started/completed at
    SessionName    *string        `json:"session_name,omitempty"`  // day_name_snapshot
    ProgramName    *string        `json:"program_name,omitempty"`  // program_name_snapshot
    Exercise       string         `json:"exercise"`       // exercise_name_snapshot
    PrimaryMuscles []string       `json:"primary_muscles"`// from joined exercises
    Sets           int32          `json:"sets"`           // count of working set_logs w/ actuals
    Reps           *int32         `json:"reps,omitempty"` // top-set reps
    TopLoadKg      *float64       `json:"top_load_kg,omitempty"`
    TopRpe         *float64       `json:"top_rpe,omitempty"`
    Videos         []HistoryVideo `json:"videos"`
}
type HistoryVideo struct {
    ID          uuid.UUID `json:"id"`
    SetIndex    int32     `json:"set_index"`   // 0-based within the block
    DurationSec *float64  `json:"duration_sec,omitempty"`
    Note        *string   `json:"note,omitempty"`
}
```

`ListParams` (service/repo input): `Limit, Offset int32`, `Query string`,
`Muscle string`, `Filmed bool`, `From, To *time.Time`, `Sort, Dir string`.

> Loads are stored in **kg** (`set_logs.actual_load_kg`); the design shows **lb**.
> Convert in the FE with existing [`kgToLbRounded`](../frontend/src/lib/units.ts) —
> never in the API.

`history/repository.go` — reuse the GORM-gen `query` API + `Preload` style from
[`sessions/repository.go`](../backend/internal/sessions/repository.go):
- Base query on `session_exercises` joined to `sessions` (owner, date, snapshots,
  `deleted_at IS NULL`, `state <> 'planned'`) and `exercises` (for
  `primary_muscles`); preload `SetLogs` and their `set_videos`.
- Restrict to *logged* rows (at least one working set_log with actuals).
- Apply params in SQL: `q` → `ILIKE` on `exercise_name_snapshot`; `muscle` →
  Postgres array containment on the `muscle[]` column (`primary_muscles @> ARRAY[?]::muscle[]`);
  `filmed` → `EXISTS` set_videos; `from`/`to` → session date range; `sort`/`dir`
  → `date` (session date), `weight` (top actual_load_kg), `exercise` (name).
- `Count()` for `Total`, then `Limit`/`Offset` for the page.
- Model fields confirmed present: `Session.StartedAt/CompletedAt/State`,
  `SetLog.ActualLoadKg/RepsActual/ActualRpe/SetType/State`,
  `SetVideo.SetLogID/DurationSec/Note/DeletedAt`,
  `Exercise.PrimaryMuscles (pq.StringArray, muscle[])`.

`history/mapper.go` — aggregate each session_exercise's set_logs → `Sets`,
top-set `Reps`/`TopLoadKg`/`TopRpe`, and map filmed set_videos to `HistoryVideo`
(hand-mapper, same approach as [`sessions/mapper.go`](../backend/internal/sessions/mapper.go)).

Tests: `repository_test.go` (real query paths / filters — follow existing session
repo test setup), `mapper_test.go` for aggregation edge cases.

**STOP — review before commit.**

### Step 2 — service (with tests)

`history/service.go` — validate + clamp params (default `limit` 25, cap 100;
`offset` ≥ 0; whitelist `sort ∈ {date,weight,exercise}`, `dir ∈ {asc,desc}`;
`from ≤ to`), call the repo, map to `HistoryPage`. Mirror `sessions/service.go`
validation/error-wrapping style (`apierr.ErrInvalidInput`). `service_test.go`
with a hand-written fake repository (no mock libs, per CLAUDE.md).

`muscle` is deliberately **not** validated against a hardcoded Go list — the DB
`muscle` enum is its single source of truth. An unknown value reaches Postgres,
which rejects the `ARRAY[?]::muscle[]` cast (SQLSTATE 22P02); the repository maps
that to the `ErrInvalidMuscle` sentinel and the service turns it into a 400. This
avoids an enum copy in Go that would silently drift from the schema.

**STOP — review before commit.**

### Step 3 — handler + router wiring (with tests)

`history/handler.go` — `GET /api/history`, parse query params, `auth.MustPrincipal`,
swagger doc comments in the sessions-handler style (`@Tags History`), map service
errors to `apierr` responses. Register in
[`server/router.go`](../backend/internal/server/router.go): construct
`historyRepo/Service/Handler` alongside sessions and add `historyHandler.Register(api)`
inside the authenticated `/api` group. `handler_test.go` following
`sessions/handler_test.go`.

**STOP — review before commit.**

### Step 4 — codegen (docs + typed client)

One additive Flyway migration ships with this feature —
`V4__004_exercise_muscles_gin.sql` (a GIN index on `exercises.primary_muscles`
so the muscle filter is index-backed). It adds no table/column, so **no
`cmd/gen/main.go` change and no model regen** are needed. Apply it with
`make db-reset` (or `make db-up`). Note the `gorm.io/gen` bump to v0.3.29: the
committed `models/generated` + `query` files still compile against it as-is;
re-run `make generate` here and review the (expected-mechanical) diff so the
generated output matches the tool version. Then:
- `make swagger` — regenerate `backend/docs/`.
- `cd frontend && pnpm api_generate` (API must be running) → new `HistoryApi.ts`
  + `HistoryPage`/`HistoryEntry`/`HistoryVideo` models.
- Add `historyApi` to [`ServiceApis`](../frontend/src/services/data.ts) (one line
  per API slice, per the file's own note).

Review the generated diff (it can be large but is mechanical).

**STOP — review before commit.**

---

## Frontend

Style with Tailwind only; one named component per file; the design's `history.css`
is a visual reference translated to utilities, not copied.

### Step 5 — route + data hook + page shell

- Un-stub the route in [`router.tsx`](../frontend/src/router.tsx): `historyRoute.component`
  → `lazyRouteComponent(() => import("@/routes/history"), "HistoryPage")` (same
  pattern as `todayRoute`/`coachRosterRoute`).
- `frontend/src/routes/history.tsx` — the **single** route component (doctrine:
  "never fork a page"). Owns filter/sort/page state via `useState`, reads
  `useIsMobile`, and branches to `MobileHistory` vs the desktop section only at
  the presentation layer — structured like [`today.tsx`](../frontend/src/routes/today.tsx).
  Reuse the app shell ([`app-layout.tsx`](../frontend/src/components/workout/app-layout.tsx),
  [`sub-bar.tsx`](../frontend/src/components/workout/sub-bar.tsx)) rather than the
  design's `.appbar`/`.subbar` markup.
- `frontend/src/hooks/use-history.ts` — `useQuery` keyed on all filter/sort/page
  params, calling `historyApi.apiHistoryGet(...)`. Follow existing hook
  conventions (`use-workout-program.ts`); no `useEffect` for derived state — page
  reset on filter change is expressed in the query key + handlers.

Ship this step showing the log rendering with default params (no toolbar yet is
fine, or a minimal one) so the data path is reviewable end-to-end.

**STOP — review before commit.**

### Step 6 — desktop table + pager + toolbar

Under `frontend/src/components/history/`:
- `history-table.tsx` — TanStack Table (columns Date / Exercise / Sets / Reps /
  Weight / RPE / Video), following [`workout-table.tsx`](../frontend/src/components/workout/workout-table.tsx)
  and reusing [`ui/table.tsx`](../frontend/src/components/ui/table.tsx). RPE ≥ 9
  accent and the `filmed/total` video badge carry over; empty state per the
  design's `.off-state`.
- `history-toolbar.tsx` — search input, **muscle** selector (real enum values),
  filmed-only toggle, date-range slot, sort field + direction. Reuse
  `ui/input.tsx`, `ui/toggle`/`toggle-group.tsx`, `ui/dropdown-menu.tsx`. Emits
  param changes upward to the route.
- `date-range-picker.tsx` — **use shadcn**, don't hand-port the design's calendar.
  shadcn is configured ([`frontend/components.json`](../frontend/components.json),
  style `base-nova`) but `popover` + `calendar` aren't installed. Add via CLI
  (`pnpm dlx shadcn@latest add popover calendar`; pulls `react-day-picker` + date
  lib) and compose `Popover` + `Calendar mode="range"` with the design's preset
  buttons (All time / Last 30 / Last 90 / This block). Escape/outside-click come
  from Radix Popover.
- `history-pager.tsx` — rows-per-page select + prev/next + "N–M of TOTAL", driven
  by server `limit`/`offset`/`total`. Prefer shadcn `pagination`
  (`pnpm dlx shadcn@latest add pagination`); if its page-link model doesn't fit
  the "rows-per-page + range label + prev/next" shell cleanly, build from the
  design's `.hist-pager` markup — either is acceptable.

Tests: filter param wiring, pager math, empty state (Vitest + Testing Library).

**STOP — review before commit.**

### Step 7 — read-only video review dialog

- `history-video-dialog.tsx` — read-only player + per-set switcher + set context
  (Set / Reps / Load / RPE) + athlete note, porting the design's `HistoryVideo`.
  It is the **read-only subset** of the existing upload path — compare against
  [`block-video-dialog.tsx`](../frontend/src/components/workout/block-video-dialog.tsx)
  / `video-upload-dialog` and reuse the playback pieces (playback URL via the
  videos API); no upload UI. "Send to coach" is out of scope (see below).
- `use-history-table.ts` — small shared headless hook if desktop + mobile need
  shared interaction state (open entry, current set), per the fork doctrine.

Tests: set-switching, note vs no-note, single vs multi-video.

**STOP — review before commit.**

### Step 8 — mobile fork

> As built: no `mobile-history.tsx`, since CLAUDE.md forbids page forks. The fork sits
> lower, at `mobile-history-toolbar.tsx` and `mobile-lift-card.tsx`; both share
> `use-history-table.ts` and the same controls as desktop.

- `mobile-history.tsx` + `mobile-lift-card.tsx` — card list + a sort/range bottom
  sheet + full-screen video sheet, following the existing mobile fork exemplars
  ([`mobile-exercise-card.tsx`](../frontend/src/components/workout/mobile-exercise-card.tsx),
  `mobile-today.tsx`) and the phone bottom-sheet pattern already used for the
  set-video dialogs. Both variants share the same `use-history` hook and the same
  leaf widgets (video dialog, muscle/sort controls) — markup may fork, logic and
  interactive leaves may not.

Tests: mobile card render + sheet open/close.

**STOP — review before commit.**

---

## Verification (run after the relevant steps; full pass at the end)
1. Backend: `cd backend && make test` and `make test-cover`.
2. Stack up + codegen: `make db-up`, `make run`; then `make swagger` and
   `cd frontend && pnpm api_generate`.
3. Frontend gates: `pnpm typecheck`, `pnpm lint`, `pnpm test`.
4. Manual E2E via the Browser pane (dev-run gotcha: `.env` `AUTH_BYPASS_USER_ID`
   must equal a real seeded `users.id`). Open `/history` and verify: log loads
   newest-first; search + muscle + filmed + date range + sort each re-query and
   reset to page 1; pager prev/next + rows-per-page hit the server; video button
   opens the read-only dialog and switches sets; empty state shows when filters
   exclude everything. Confirm the mobile fork at ≤767px (`MOBILE_MAX_WIDTH`):
   card list, bottom-sheet filters, full-screen video sheet, bottom tab bar.
   Screenshot both viewports.

## Out of scope / follow-ups
- **Normalize exercise↔muscle into a junction table** (`exercise_muscles(exercise_id,
  muscle, role)`), retiring the `primary_muscles`/`secondary_muscles` arrays.
  This makes the muscle filter a plain typed, indexable join (removing the one
  `NewUnsafeFieldRaw` helper), is FK-enforceable, and is analytics-friendly. It
  is a schema normalization broader than History (touches display, secondary
  muscles, seed data, and the exercise write path), so it lands as its **own
  PR after** this feature. Until then: array + GIN index + the typed helper.
- "Send to coach" from the video dialog (design shows it; wire to the coaching
  flow later).
- Global `⌘K` exercise search in the header (design chrome, not History-specific).
- Coach-side viewing of an athlete's history (v1 is owner-only).
- Analytics/aggregations beyond the log list.

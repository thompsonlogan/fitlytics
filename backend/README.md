# Fitlytics Backend

Go API server for the Fitlytics workout tracking app. Built with [Gin](https://github.com/gin-gonic/gin) + [GORM](https://gorm.io/), authenticated via [WorkOS](https://workos.com/).

## Prerequisites

- Go 1.26+
- Docker & Docker Compose (for Postgres + Flyway)
- [swag CLI](https://github.com/swaggo/swag) for Swagger generation (`make swagger-install`)

## Getting started

```bash
# 1. Start Postgres + apply migrations
make db-up

# 2. Copy .env.example to .env and fill in your WorkOS keys
cp .env.example .env

# 3. Run the API
make run
```

The API starts on `http://localhost:8080` by default. Swagger UI is available at `/swagger/index.html`.

## Project structure

```
cmd/api/              — HTTP entrypoint
cmd/gen/              — GORM gen code generator (DB-first model scaffolding)
internal/
  models/             — Hand-written types (JSONB, future custom types)
  models/generated/   — GORM gen output (DO NOT EDIT)
  query/              — GORM gen type-safe query API (DO NOT EDIT)
  programs/           — Program aggregate (handler, service, repository, DTOs)
  sessions/           — Session aggregate (same layered pattern)
  users/              — User resolution + just-in-time provisioning from WorkOS
  auth/               — JWT verification, WorkOS client, principal middleware
  config/             — Env var loading
  database/           — GORM connection setup
  server/             — Router wiring + graceful shutdown
  handlers/           — Shared handlers (health, auth callback, /me)
  middleware/         — Request logging
  docs/               — Swagger/OpenAPI (generated, git-ignored)
```

## Code generation (GORM gen)

The backend is **database-first**: the Postgres schema is the source of truth, and Go structs are reverse-engineered from it using [gorm.io/gen](https://gorm.io/gen/).

### When to regenerate

After any Flyway migration that changes the schema:

```bash
make db-reset      # apply migrations (or db-up if not running)
make generate      # regenerate models + query API
```

### When to update `cmd/gen/main.go`

The generator config (`cmd/gen/main.go`) needs manual updates when a migration introduces:

| Schema change | What to update in `main.go` |
|---|---|
| New table | Add `g.GenerateModel("table_name")` + include in `ApplyBasic` |
| New custom Postgres type (enum, array) | Add entry to `WithDataTypeMap` |
| New FK relationship (or new nav field needed) | Add `gen.FieldRelate` call on the parent model |
| FK column that breaks GORM naming convention | Add `GORMTag` override in the `FieldRelate` config |

Standard column types (varchar, int, bool, timestamptz, etc.) are mapped automatically — no config changes needed.

### How it works

`cmd/gen/main.go` connects to the live database, introspects the schema, and generates:

- **`internal/models/generated/*.gen.go`** — GORM model structs with tags (one per table)
- **`internal/query/*.gen.go`** — Type-safe query builders (one per table)

Hand-written types like `JSONB` live in `internal/models/` (the parent package) and are imported by the generated models.

### Example: adding a new enum + table

1. Write the migration:
   ```sql
   CREATE TYPE difficulty AS ENUM ('easy', 'medium', 'hard');
   CREATE TABLE IF NOT EXISTS templates ( ... difficulty difficulty NOT NULL ... );
   ```

2. Update `cmd/gen/main.go`:
   ```go
   // In WithDataTypeMap:
   "difficulty": func(gorm.ColumnType) string { return "string" },

   // Before ApplyBasic:
   template := g.GenerateModel("templates", softDelete)

   // In ApplyBasic:
   g.ApplyBasic(..., template)
   ```

3. Run `make db-reset && make generate`

## Makefile targets

| Target | Description |
|---|---|
| `make run` | Start the API server |
| `make build` | Compile to `bin/api` |
| `make test` | Run all Go tests |
| `make test-cover` | Tests + HTML coverage report |
| `make generate` | Regenerate GORM models from live DB |
| `make swagger` | Regenerate OpenAPI docs |
| `make swagger-install` | Install the swag CLI |
| `make db-up` | Start Postgres + Flyway (clean migrate) |
| `make db-down` | Stop database containers |
| `make db-reset` | Destroy volume + restart (full schema reset) |

## Environment variables

Required:

| Variable | Purpose |
|---|---|
| `DATABASE_URL` | Postgres connection string |
| `WORKOS_API_KEY` | WorkOS API key |
| `WORKOS_CLIENT_ID` | WorkOS client ID (JWKS/issuer derived from this) |
| `WORKOS_REDIRECT_URI` | OAuth callback URL |
| `APP_URL` | Frontend URL for post-login redirect |
| `R2_ENDPOINT` | Cloudflare R2 S3 endpoint (`https://<account>.r2.cloudflarestorage.com`) |
| `R2_BUCKET` | R2 bucket name for set videos |
| `R2_ACCESS_KEY_ID` | R2 access key ID |
| `R2_SECRET_ACCESS_KEY` | R2 secret access key |

Optional:

| Variable | Default | Purpose |
|---|---|---|
| `APP_ENV` | `development` | `development` or `production` |
| `HTTP_HOST` | `127.0.0.1` in development, all interfaces in production | API listen address |
| `HTTP_PORT` | `8080` | API listen port |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `AUTH_BYPASS_USER_ID` | — | Skip JWT auth in dev (set to a `users.id` UUID) |
| `VIDEO_UPLOADS_ENABLED` | `false` | Allow new upload grants and retries of reservations |
| `MAX_VIDEO_BYTES` | `104857600` | Per-upload size cap in bytes (100 MiB) |
| `MAX_VIDEOS_PER_USER` | `5` | Max active videos per user |
| `MAX_VIDEOS_PER_DAY` | `10` | Max accepted upload reservations per rolling 24h |

See the [deployment plan](../.plan/DEPLOYMENT.md) before enabling uploads.

## Testing

```bash
make test          # run all tests
make test-cover    # with HTML coverage report
```

Tests use Go stdlib `testing` with hand-written fakes (no mock generation libraries). Test files live alongside the code they test.

## Architecture

Follows a layered pattern per domain aggregate:

```
Handler (HTTP) → Service (business logic) → Repository (data access)
```

- Handlers parse requests, call services, write responses
- Services orchestrate and map between models and DTOs
- Repositories own GORM queries and preload chains
- Navigation fields (e.g. `Program.Weeks`) use GORM `Preload()`, not eager loading

## Video cleanup (Flyway V5)

Use a separate private R2 bucket per environment. Scope the API token to
list, read, copy, write and delete in that bucket. The only disposable
prefix in **each** bucket is `staging/` (example `staging/{attempt}/{uuid}`).
Set one-day lifecycle expiration only there. Test that `videos/{attempt}/{uuid}.mp4`
and `users/{owner}/set-videos/{uuid}.mov` do not match. Expiration does not
settle a database reservation.

The API always queues removal in the same transaction as deletion or
replacement. Physical removal waits for the worker. Keep job and attempt
history for retries, reconciliation and rolling quotas. Settling an attempt
clears its original name, note and duration. Quarantined objects still
consume storage. Keep object keys, filenames and signed URLs out of logs.

| Backend runtime variable | Default | Usage |
| --- | --- | --- |
| `VIDEO_CLEANUP_ENABLED` | `false` | Run on one API replica first. |
| `VIDEO_CLEANUP_DRY_RUN` | `true` | Only write inventory checkpoints and findings. |
| `VIDEO_CLEANUP_INTERVAL` | `1m` | Poll interval, 1s to 1h. |
| `VIDEO_CLEANUP_CONCURRENCY` | `2` | Concurrent deletes per replica, 1 to 8. |
| `VIDEO_CLEANUP_APPROVED_RUN` | unset | Reviewed clean run UUID required for deletion. |

1. Enable in dry run. Each replica requires a fresh full scan on startup.
   The runner lists the dedicated bucket one page per poll and repeats
   daily. Allow extra polls for a resumed checkpoint. Review these queries
   privately with the `fitlytics` search path.

   ```sql
   select id, target, started_at, completed_at, listed, anomalies, stuck, failure
   from video_inventory_runs order by started_at desc limit 5;
   select run_id, finding, count(*) from video_inventory_items
   where finding is not null group by run_id, finding;
   select state, last_failure, count(*), min(due_at), max(attempts)
   from video_delete_jobs group by state, last_failure;
   ```

2. Check the environment, endpoint, bucket, completion, plausible count,
   zero anomalies, findings and due jobs. Investigate missing or resized
   clips without removing history. Unknown keys stay untouched. Two complete
   sightings at least a day apart flag them for manual review. Inspect legacy
   records separately. Never authorize a prefix delete.
3. In an isolated staging bucket with disposable data, set the reviewed
   UUID, disable dry run and restart. Test abandonment, replacement and
   deletion, then restart during cleanup. Verify the old object disappears,
   the job reaches `done`, the live clip plays and a slot is reusable.
   Repeat dry-run review with the production bucket's own UUID before enabling
   there. A new anomaly requires a new clean approval. Incomplete inventories
   block deletes. More than 25 late arrivals in one report also block deletes.
4. Monitor due jobs and stuck counts. Each poll handles up to 25 jobs per
   replica. Claims expire after one minute. Check permission failures against
   a disposable object and pause the worker until permissions are verified.
   Eight failures quarantine a job. Investigate the key and references before
   any manual retry. Keep cleanup disabled during [restores](../database/BACKUPS.md).

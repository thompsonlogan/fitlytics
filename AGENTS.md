# Fitlytics repository instructions

Read [CLAUDE.md](CLAUDE.md) for the project layout, build commands and code generation workflow.

## Database access

- Use the generated GORM Gen queries in `backend/internal/query` and models in `backend/internal/models/generated` for all database access in Go, including workers and tests. Use typed fields, predicates, joins and assignments instead of string column names or SQL fragments.
- Use raw SQL only when the generated API cannot express a required operation safely, such as a PostgreSQL advisory lock. Keep the exception small and parameterized, document why it is necessary and explain it in the PR. Convenience alone is insufficient.
- Keep schema changes in Flyway migrations. Regenerate models and queries through `backend/cmd/gen` and never edit generated files by hand.
- Check changed database code for avoidable raw SQL before opening or updating a PR. Exercise database behavior against disposable PostgreSQL.

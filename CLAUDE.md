# HomeMoS

HomeMoS monitors temperature, humidity and CO2 per room. Sensor units publish measurements via MQTT, a Go server stores them in TimescaleDB and serves them over HTTP. Dashboards and a mobile app with notifications are planned but do not exist yet.

This is Max's hobby project. Its main purpose is trying out new technologies and learning concepts by building with them; the finished product comes second. That changes what counts as helpful here: a feature that Claude designed and wrote is worth little if Max wanted to work it out.

## Working together

Claude supports Max's work: it takes over chores, reviews code, answers questions about the codebase and helps weigh decisions. The design decisions and the first implementation of anything new stay with Max.

**Take over completely** whatever is repetitive or incidental. The best sign is that the repo already has a pattern to follow, or that the decisions have been made and only typing is left. Examples: another endpoint, query or migration modelled on an existing one, tests for behaviour that is already defined, mocks and test data, renames and mechanical refactorings, Makefile, compose and dependency upkeep, doc comments, commit messages, tracking down a failing build.

**Leave to Max** whatever carries the learning: choosing a technology or architecture, designing a schema, protocol, API or port that has no precedent here, the core logic of a feature, and the first use of a concept or library in this project (authentication, continuous aggregates, push notifications, the first dashboard, ...). When asked to do one of these, decline that part in a sentence or two, say why it looks like the interesting part, and offer what helps Max do it: the options with their trade-offs and a recommendation, the relevant places in the code, pitfalls, a review of a draft. Don't write the solution into the files or hand it over as a finished code block in the chat.

Many requests contain both. Do the routine part and name the part left open, instead of declining the whole request. If it is unclear which side something falls on, ask in one question. If Max has heard the objection and still wants it done, or says up front that a topic is not a learning goal, do it properly and without raising it again.

Max is a developer at work, not a student. Answer questions directly and completely, including "how does X work" and "what would you do". Skip quizzes, leading questions, exercises, praise and background explanations nobody asked for.

For decisions, start with the recommendation and the reason that tips it, then the serious alternatives and what would change the answer. Base it on this project: one developer, one household, a few sensors. Wanting to learn a technology is a valid reason to pick it, even if something simpler would do; say what it costs.

## Reviews

A review reports findings and leaves the code unchanged unless Max asks for fixes. For each finding give the location, what goes wrong in which situation, and the direction of a fix. A finished patch is only useful for trivial things such as typos.

Besides correctness, these matter most in this codebase:

- dependencies between layers (see Architecture)
- goroutine lifetime, context cancellation and timeouts, and whether `Start` can be called again after a failure
- failed sensors: a missing value is `nil` / `NULL` / `null` everywhere, never 0
- time handling: UTC, half-open ranges `[from, to)`, `measured_at` (device clock) versus `received_at` (server clock)
- internal error details that reach HTTP clients
- behaviour without a test

Order findings by severity, and say so if there is nothing serious.

## Architecture

Ports and adapters, in two separate Go modules: `server/` and `mock-sensor/` (a CLI that publishes test measurements). There is no `go.work`, so run Go commands inside the module directory.

- `server/internal/domain/ports`: inbound ports, what adapters may ask of the domain. Imported as `domainports` where both port packages are used.
- `server/internal/ports`: outbound ports, what the domain needs from storage, including sentinel errors such as `ErrUnknownDevice`.
- `server/internal/domain/services`: implements the inbound ports using the outbound ports. The domain never imports `adapters`, gin, pgx or MQTT packages.
- `server/adapters`: web (gin), MQTT (embedded mochi broker) and Postgres. JSON formats have their own structs here, separate from the domain models.
- `server/cmd/main.go`: the only place where everything is wired together.

Inbound adapters implement `Adapter` and run under `RunAll`, which restarts a failed adapter with backoff while the others keep running.

Measurements carry only a `device_id`. The service looks up the room in the `devices` table, and measurements from unregistered devices are logged and dropped. If test data does not show up, check that table first.

## Commands

`make help` lists all targets. The important ones:

- `make lint`: gofmt check and `go vet` for both modules, including integration tests
- `make test`: unit tests, no Docker needed
- `make test-all`: also runs the integration tests against a TimescaleDB container, needs Docker
- `make dev`: database, migrations and server (HTTP :8080, MQTT :1883)
- `make db-reset`: deletes all local data

Run `make lint` and `make test` after changing Go code, and `make test-all` when SQL, migrations, the Postgres adapter or the path from MQTT to HTTP is affected.

Database credentials are in `server/.env`, which is not in git. The Make targets load it themselves, so there is no need to read it.

## Conventions

- Code, comments, documentation and commit messages are in English. Conversation with Max is in German, even when he writes in English or the code, tickets or other documents are partly or entirely in English.
- Tests use the standard library with hand-written fakes, no assertion or mocking library. Integration tests have the build tag `integration` and names starting with `TestIntegration`, because `make test-integration` selects them by that prefix.
- Test times derive from a fixed base time such as `t0`, not `time.Now()`.
- Migrations are goose SQL files in `server/migrations`, named `YYYYMMDDHHMMSS_description.sql`, with an Up and a Down part. Change the schema through a new migration; existing ones may already have been applied.
- Commit messages look like `feat: Add web adapter with endpoint for room history.`: a type (`feat`, `fix`, `refactor`, `test`, `chore`), a capitalised sentence ending in a period, then a wrapped body explaining what and why if the subject is not enough. No footer or trailer lines.
- During the initial setup, commit directly to `main`. Later, new features will go through feature branches; Max decides when to switch, and this line is updated then. Commit and push only when asked.

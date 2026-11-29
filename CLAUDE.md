# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
make run                      # go run ./cmd/api (reads .env; copy from .env.example first)
make reindex                  # go run ./cmd/reindex: re-embed notes of an older GEMINI_EMBEDDING_MODEL
make docker-up                # dev Postgres + migrations + Mailpit + Redis via compose (docker-down to stop)
make test                     # starts postgres-test + mailpit-test + redis-test, runs ALL tests, always tears them down
make test-db-up               # start only the test services (Postgres 55432, Mailpit SMTP 51025 / API 58025 and Redis 56379)
make test-run                 # go test ./... against already-running test services
go test -count=1 ./internal/integration -run TestRegisterLoginMe   # single test (test services must be up)
make lint                     # go vet ./...
make generate                 # sqlc + swag + wire (see "Generated code")
make migrate-create name=xxx  # new sequential migration in db/migrations
```

Codegen tools (sqlc, wire, swag, migrate) run via `go run <tool>@<pinned version>`; versions are pinned at the top of the `Makefile`. No global install needed.

## Architecture

Clean architecture; dependencies point inward:

```
delivery/http ──► usecase ──► domain ◄── repository/postgres
                                 ▲
                                 └── infrastructure (session tokens, bcrypt, pgx pool, SMTP, Redis, Gemini)
```

- `internal/domain` holds entities, the interfaces (`UserRepository`, `SessionRepository`, `TokenService`, `PasswordHasher`, `EmailSender`, `KeyValueStore`, `LanguageModel`, `Embedder`) and sentinel errors. It must not import other internal packages. `usecase` imports only `domain`.
- Errors flow upward as domain sentinels (`ErrNotFound`, `ErrEmailTaken`, `ErrInvalidCredentials`, `ErrInvalidToken`). Repositories translate DB errors into them (unique violation → `ErrEmailTaken`; no rows and malformed UUID → `ErrNotFound`). Match Postgres error codes with `errors.As(err, &*pgconn.PgError)` and the constants from `github.com/jackc/pgerrcode` (e.g. `pgerrcode.UniqueViolation`) — never string literals like `"23505"` or new local constants. `delivery/http/response.Fail` is the single place mapping them to HTTP status; unknown errors become a logged 500.
- Handlers wrap payloads as `{"data": ...}` / `{"error": {"message": ...}}`.
- `internal/logging` is cross-cutting: `main` installs its logger with `slog.SetDefault`, and delivery adds request fields to the context with `logging.With`. `domain` must not import it; `usecase` doesn't need to (see "Logging").
- `internal/di/wire.go` (build tag `wireinject`) defines provider sets per layer; `wire_gen.go` is the generated result. `App` (in `app.go`) holds the `*http.Server`. A new interface binding needs a `wire.Bind` in the same set as the concrete provider (e.g. `handler.Pinger` ← `*pgxpool.Pool` is bound in `infraSet`), otherwise Wire fails.
- `cmd/api/main.go` loads config, calls `di.InitializeApp`, serves with graceful shutdown. It also carries the swag general-API annotations.
- Config is env-only (`internal/config`, `caarlos0/env`; `.env` is auto-loaded via godotenv).

## Adding a feature (touches every layer, in this order)

1. `make migrate-create name=...` and write the `up`/`down` SQL.
2. Add queries to `db/queries/*.sql` → `make sqlc`.
3. Domain: entity + repository interface (+ new sentinel errors) in `internal/domain`.
4. Repository in `internal/repository/postgres`: wrap the sqlc queries, map DB errors with `mapErr(err, "<op>")` from `errors.go` (a table-specific mapper checks its own codes with `pgCode` first, as `mapNoteTagErr` does), convert sqlc rows with a `toDomain`.
5. Usecase in `internal/usecase`, depending only on domain interfaces.
6. DTOs in `delivery/http/dto`, handler in `delivery/http/handler`, route in `router.go` (add new handlers to `NewRouter`'s params). New sentinel errors need a case in `response.Fail`.
7. Register constructors (and `wire.Bind` for interfaces) in `internal/di/wire.go` → `make wire`.
8. Swag annotations on the handler → `make swag`.
9. Integration tests in `internal/integration`; add new tables to the `TRUNCATE` in `resetDB`.

## Generated code — do not hand-edit

| Output | Source | Regenerate |
|---|---|---|
| `internal/infrastructure/database/sqlc/` | `db/queries/*.sql` + `db/migrations` (schema) | `make sqlc` |
| `internal/di/wire_gen.go` | `internal/di/wire.go` | `make wire` |
| `docs/` (Swagger) | `@` annotations on handlers and `cmd/api/main.go` | `make swag` |

`internal/delivery/http/router.go` imports `docs` for its side effect, so the project does not build until `docs/` exists. sqlc maps `uuid` to Go `string`; `down.sql` files are ignored by sqlc. `sqlc/notes.go` and `sqlc/note_tags.go` are the exception: hand-written queries that sqlc leaves alone (`GetNotes`/`CountNotes` build their filter at runtime). Put static queries in `db/queries` instead.

## Testing

All tests are integration tests in `internal/integration` against a real PostgreSQL, a real Mailpit, a real Redis and the real Gemini API (compose services `postgres-test`, `mailpit-test` and `redis-test`, profile `test`) — **no mocks**; keep it that way. `TestMain` applies the real migrations with golang-migrate, then builds the HTTP handler via `di.InitializeApp`, i.e. the production Wire graph. Tests call `resetDB(t)` (TRUNCATE) first, email tests call `resetMail(t)` and read the result through Mailpit's REST API and Redis tests call `resetRedis(t)` (FLUSHDB). The `register` helper goes through the whole sign-up: it reads the code from the newest mail to the address in Mailpit (`mailedCode`) and verifies it, so the user already has one session afterwards (`deleteSessions` before a test reads "the" session). `loadTestConfig` sets `Registration.MaxSends` high because many tests register the same address; tests of the cap lower it on a `newTestHandler` app. They run sequentially because they share one DB, one inbox and one Redis, so don't add `t.Parallel()` or a second package that uses them. Logging tests call `captureLogs(t)`, which swaps the slog default for a JSON buffer until the test ends (another reason not to run in parallel); `TestMain` installs a real default logger first (text, stderr, `TEST_LOG_LEVEL`) because restoring slog's built-in default would leave the `log` package writing into the old buffer. The panic/500 test mounts the real middleware on its own small Gin engine, since no app route fails on purpose. If any service is down the suite fails (it does not skip). Gemini is a paid API that cannot run in compose, and the app needs it to embed notes, so the suite needs `TEST_GEMINI_API_KEY` and `TestMain` fails at once without it; every run is billed for embeddings and the generation tests (`TEST_GEMINI_MODEL` and `TEST_GEMINI_EMBEDDING_MODEL` override the models). Tests never read `GEMINI_API_KEY`, so a key in `.env` is not billed. Outage tests point `GEMINI_BASE_URL` at a local reverse proxy (`geminiOutage`) that forwards to the real Gemini API but answers the requests its matcher picks (e.g. `isEmbedCall`) with 503. Override with `TEST_DB_PORT` / `TEST_SMTP_PORT` / `TEST_MAILPIT_PORT` / `TEST_REDIS_PORT` / `POSTGRES_IMAGE` / `REDIS_IMAGE`.

The assistant tests talk to the real model, which is not deterministic: give unambiguous commands and assert on the database and the ids in the response, never on the wording of the reply.

Mailpit in the suite runs plaintext without auth, so the TLS and AUTH paths of `SMTPSender` are not covered there beyond checking that `starttls` refuses to fall back to plaintext. The same goes for `redis-test` and `NewRedisClient`: only the refusal to fall back from TLS is covered. The Gemini and embedder timeout tests use a local TCP listener that never answers through `GEMINI_BASE_URL` (`stalledServer` in `main_test.go`).

## Logging

- Log only through the `slog` default and always with the request context: `slog.InfoContext(ctx, ...)`, `slog.ErrorContext(ctx, ...)`. The handler from `logging.New` adds `request_id` and `user_id` from the context, so no layer passes them by hand and `usecase` imports nothing beyond stdlib for logging. Don't inject a `*slog.Logger` through Wire and don't add another logging library.
- `middleware.RequestLogger` writes exactly one `request` line per request (5xx → ERROR, else INFO; a successful `/api/v1/health` is skipped). Don't log the same failure again in a handler: attach it with `c.Error(err)` (as `response.Fail` does for unknown errors) and it lands in that line as `err`.
- Repositories, usecases and infrastructure don't log errors; they return them, and an error that is not a domain sentinel is wrapped with the operation that failed (`mapErr(err, "list notes")` in repositories, `"redis set: %w"` style in infrastructure). That text is all the request line shows. Each layer adds only context the layer below did not already give, so a usecase passes a repository error on unchanged. A usecase logs only an error it deliberately swallows (best-effort work) or work outside a request (a job or worker), where no `RequestLogger` runs.
- `middleware.Auth` adds `user_id` to the context; a new middleware that learns something request-wide does the same with `logging.With`.
- Never log request bodies, the `Authorization` header, session tokens, passwords, API keys or `DBConfig.DSN()`. Log the route pattern (`c.FullPath()`), never the raw URL, so query strings stay out.
- `X-Request-ID` from the client is reused only if it is ≤ 64 chars of `[A-Za-z0-9._-]`; otherwise a new one is generated. It is echoed in the response so a user can quote it.
- `gin.SetMode` runs in `NewRouter` before `gin.New`; setting it later lets Gin print debug output in production.
- `ip` comes from `c.ClientIP()`, which believes `X-Forwarded-For` only from a peer in `TRUSTED_PROXIES` (see "Gotchas").

## Gotchas

- Auth is stateful: `login` inserts a row in `sessions` and returns an opaque random token; only its SHA-256 is stored. The `Auth` middleware calls `AuthUsecase.Authenticate`, which hits the DB on every request (and bumps `last_used_at`). Unknown, revoked and expired sessions all surface as `ErrInvalidToken`.

- Login returns the same `ErrInvalidCredentials` for unknown email and wrong password (no user enumeration); tests assert this.

- `c.ClientIP()` (the `ip` of the request log line, and `sessions.ip_address` at login) believes `X-Forwarded-For` / `X-Real-IP` only when the TCP peer is in `TRUSTED_PROXIES`. Gin's own default trusts every peer, so `NewRouter` always calls `SetTrustedProxies`; an empty list becomes `nil` (trust none). An invalid entry makes `NewRouter`, and so `InitializeApp`, fail at boot. `TRUSTED_PLATFORM` (e.g. `CF-Connecting-IP`) is believed from any peer, so it is only safe when the platform is the only way in. Tests that need another config build a second app with `newTestHandler`; `httptest.NewRequest` uses peer `192.0.2.1`.

- Postgres needs the pgvector extension: migration 000003 runs `CREATE EXTENSION vector`, so compose uses the `pgvector/pgvector` image (a `POSTGRES_IMAGE` override must include it too) and a hosted database must offer it. `NewPgxPool` registers the pgvector types in `AfterConnect`, so the app fails at boot while the extension is missing, i.e. before the migrations have run.

- `domain.EmailSender` (bound in `infraSet`) is consumed by `AuthUsecase`, so `InitializeApp` builds `NewSMTPSender`: an invalid `SMTP_FROM_ADDRESS` or `SMTP_TLS_MODE` stops the app from booting. `InitializeReindexer` does not build it.

- `EmailSender.Send` is synchronous and opens a new connection per call, so calling it from a request path adds the SMTP round trip to the response time. Register and resend wait for it on purpose: on Vercel, work in a goroutine that outlives the response is not reliable. A server that cannot be reached or refuses the message wraps `ErrEmailUnavailable` (503, the SMTP error goes to the request log line); an invalid message does not.

- Sign-up verifies the email with a 6-digit code (`usecase/auth_registration.go`). `POST /auth/register` creates no user: it keeps `{name, email, password_hash, code_hash}` in Redis at `otp:register:pending:<verification_id>` for `REGISTER_OTP_TTL`, mails the code and answers 202 with the `verification_id`. `POST /auth/register/verify` (id + code) creates the user and logs it in through `startSession`, the same code path as `Login`. The id goes to the client and the code to the mailbox, so verifying needs both: whoever registers another person's address can neither finish nor hold the address. Registrations of one address are independent, and the first verified wins through the unique email (`ErrEmailTaken`, 409, which also drops the loser). The registration is deleted only after `users.Create` succeeds, so a DB error does not use up the code. Attempts are counted (`otp:register:attempts:<id>`) before the code is compared; the `REGISTER_OTP_MAX_ATTEMPTS`-th wrong code drops the registration (`ErrTooManyAttempts`). `POST /auth/register/resend` replaces the code and resets the attempts, at most once per `REGISTER_OTP_RESEND_COOLDOWN` (`otp:register:cooldown:<id>`, `SetNX`). Every code mailed, first or resent, counts toward `otp:register:sends:<email>`, a fixed window of `REGISTER_OTP_MAX_SENDS` per `REGISTER_OTP_SEND_WINDOW`; that cap is what bounds the guesses an address can get. A mail that fails drops a new registration, or ends the cooldown of a resend. The key segment after `otp:register:` is fixed, so a client's id cannot name another kind of key. The mail is English and leaves out the name given at sign-up, which anyone registering someone else's address controls. Never log the code, the `verification_id` or the pending value.

- `domain.KeyValueStore` (bound in `infraSet`) is consumed by `AssistantUsecase`, so `InitializeApp` builds `NewRedisClient`, which pings Redis at boot: the app refuses to start without it. `/api/v1/health` does not check Redis.

- `KeyValueStore` rejects a non-positive TTL because go-redis reads `0` as "never expire" and `-1` as "keep the current TTL". `Incr` has to stay a single transaction for the same reason: a counter left without a TTL would lock its subject out for good.

- OTP codes and rate-limit counters share Redis with cache entries, so a production Redis with `maxmemory` must run `noeviction`. An evicting policy can drop them under memory pressure, which invalidates a pending code or resets a limit.

- `AssistantUsecase` takes `domain.LanguageModel`, so `InitializeApp` builds `llm.NewGemini`, which calls `Models.Get` for `GEMINI_MODEL` at boot: the app refuses to start with a missing or rejected key or an unknown model.

- `POST /api/v1/assistant/commands` (`AssistantUsecase.Run`) is a function-calling loop: each step is one `Generate`, the tools in `usecase/assistant_tools.go` run between steps, and the last of `ASSISTANT_MAX_STEPS` steps is sent with `ToolChoiceNone` so the model has to answer. Tools act for the user of the command, never for an id the model passes, and go through `NoteUsecase`/`NoteTagUsecase` for the ownership checks. `create_note` and `add_tag` save at once and are listed in `actions`; at most `ASSISTANT_MAX_WRITES` per command, which also bounds what a note read as instructions could make the model write. A `toolError` (unknown note, bad argument, duplicate tag, write limit) goes back to the model as an `IsError` result; any other error (e.g. `ErrEmbeddingUnavailable` from `create_note`) ends the command, and its earlier writes stay. `assistantRun.remember` keeps one `*Note` per id, so an action shows the note as it is at the end of the command. Updates and deletions of existing notes are never executed by the backend: `propose_update_note`/`propose_delete_note`/`propose_remove_tag` only validate and record a proposal (one per note and one per tag, a later one replaces it), and the app confirms it with the user and calls `PUT`/`DELETE /notes/:id` or `DELETE /tags/:id`. The backend builds the whole new title and content of an update (`append_text` adds to the current content), so the model never has to copy a note to change it. The answer follows `assistantReplySchema` (`reply`, `shown_note_ids`); ids the user has no note for are dropped. `ASSISTANT_TIMEOUT` bounds the whole command. The command text and note contents are never logged.

- `POST /api/v1/assistant/commands/audio` is the same command spoken: a multipart form with an `audio` file (its part's `Content-Type` names the type, checked by the Gemini adapter, so a wrong one is 415 only after the rate-limit counter has counted it), `conversation_id` and `timezone`. The audio goes to the model as the user's input, with no separate transcription step, and the answer follows `assistantSpokenReplySchema`, which adds `heard` (what the model understood) for the app to show. `http.MaxBytesReader` caps the body at `ASSISTANT_MAX_AUDIO_BYTES` + 64 KiB and the form is parsed in memory; a larger body or file is 413 before Gemini is called. On Vercel the platform's 4.5 MB request body limit is lower than anything above it.

- Assistant conversations live in Redis: `assistant:conv:<id>` holds `{user_id, interaction_id}` for `ASSISTANT_CONVERSATION_TTL` (at most 24h, the free tier's interaction retention, checked by `NewAssistantUsecase`), and the next command continues from that interaction with `PreviousID`. `assistant:lock:<id>` (`SetNX`, TTL `ASSISTANT_TIMEOUT` + 5s) lets one command per conversation run, taken before the state is read so two commands cannot continue from the same interaction. An unknown, expired or other user's id is `ErrConversationNotFound` (404), a held lock `ErrConversationBusy` (409). A failed command leaves the conversation where it was; failing to save it after a successful command is logged and swallowed, and the response then has an empty `conversation_id`. `assistant:rate:<user id>` (`Incr`) is a fixed window of `ASSISTANT_RATE_LIMIT` commands per `ASSISTANT_RATE_WINDOW`, counted after the conversation is opened and before the first `Generate`, so 404/409 do not count and `ErrRateLimited` (429) costs no Gemini call.

- `llm.Gemini` uses the Interactions API (`client.Interactions.Create`), not the legacy `GenerateContent`, with `store=true`: Google keeps the conversation (55 days paid tier, 1 day free tier), so a turn sends only new input plus `PreviousID`, and thought signatures are handled server-side. An old `PreviousID` stops working after that. `System`, `Tools` and `ResponseSchema` are not inherited and must be sent on every call.

- One `Generate` is one model step. When `FunctionCalls` is non-empty the caller runs them and calls `Generate` again with `PreviousID` and `FunctionResults`; there is no automatic loop.

- Function results go to Gemini as JSON text because the SDK's object form (`FunctionResultStepResult`) has no fields and would drop the result.

- Audio is sent inline only (base64). The raw total per request is capped at 14 MB so the request stays under Gemini's 20 MB limit. MIME parameters are stripped and common aliases (`audio/mp4`, `audio/x-wav`, ...) are mapped before checking the SDK's list. A missing, malformed or unlisted type wraps `ErrUnsupportedAudio` (415).

- The Interactions client retries 408/409/429/5xx and connection errors up to `GEMINI_MAX_RETRIES`. A retried create can be billed and stored twice. `GEMINI_TIMEOUT` is the `http.Client` timeout, so it bounds each attempt, not the whole retry loop. A provider failure (an API error after the retries, an empty or failed interaction) wraps `ErrLanguageModelUnavailable` (503); our own request validation does not.

- `NoteUsecase` embeds title and content (`EmbedDocuments`) on every create and update before writing, so the app needs `GEMINI_API_KEY` and refuses to boot when `NewGeminiEmbedder`'s `Models.Get` check fails. If embedding fails nothing is written and the request gets 503 with only the `ErrEmbeddingUnavailable` message; Gemini's error goes to the request log line. Each create and update waits for one Gemini round trip (plus retries).

- `notes.embedding` is `vector(768) NOT NULL` next to `embedding_model`, the model that made it. The size must equal `domain.EmbeddingDimensions`. `domain.Note.Embedding` is required by the repository's `Create`/`Update`, and reads leave it nil.

- `GET /api/v1/notes/search` embeds `q` with `EmbedQuery` and ranks in SQL by cosine distance (`<=>`), filtered by `user_id` and `embedding_model`; `score` is `1 - distance`. Notes embedded by another model are left out because their vectors are not comparable, until `make reindex` (`cmd/reindex`, `di.InitializeReindexer`, `NoteUsecase.Reindex`) embeds them again. Run it after every app instance uses the new model, or an old instance keeps writing old vectors. `SetNoteEmbedding` matches `updated_at`, so a note edited during the run keeps the embedding of that edit. `cmd/reindex` is not deployed to Vercel (its Go preset builds only `cmd/api`); run it locally against the production database. There is deliberately no vector index: Postgres narrows to the user through `idx_notes_user_id` and compares exactly (full recall). An HNSW index only pays off when one user has tens of thousands of notes, and with a `WHERE` filter it can return fewer than `limit` rows unless `hnsw.iterative_scan` is on. The static `/notes/search` route sits next to `/notes/:id`; Gin matches the static segment first.

- `domain.Embedder` (`llm.GeminiEmbedder`, `embedContent`) shares `GEMINI_API_KEY`, `GEMINI_BASE_URL` and `GEMINI_MAX_RETRIES` with `llm.Gemini`, but has its own `GEMINI_EMBEDDING_TIMEOUT` (per attempt) because embeddings are made inside requests, and checks `GEMINI_EMBEDDING_MODEL` with `Models.Get` when it is built. Retries are set per call through `HTTPRetryOptions` (408/429/5xx). An API failure wraps `ErrEmbeddingUnavailable`; invalid input (no documents, more than 100, an empty query) does not. A blank document is fine because the prefixes keep the input non-empty.

- Gemini Embedding 2 ignores `task_type`, so the task goes in the text: queries are sent as `task: search result | query: …` and documents as `title: … | text: …` (`title: none` without a title). These are the prefixes Google documents for retrieval, which is why `EmbedQuery` and `EmbedDocuments` are separate methods. Another model family may need another format.

- Each text is its own `Content`: one `Content` with several parts is embedded as one aggregated vector. Texts are cut at 32,000 runes to keep requests small, and the model silently ignores input past 8,192 tokens. Every vector has `domain.EmbeddingDimensions` (768), which Gemini normalizes; vectors of different models are not comparable.

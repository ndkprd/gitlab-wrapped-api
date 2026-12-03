# AGENTS.md

Guide for coding agents working in `gitlab-wrapped-api`.

## Layout

| Path | Purpose |
|------|---------|
| `cmd/server/main.go` | Entry point: loads config, sets up zerolog, serves, graceful shutdown. |
| `internal/config` | Env loading and validation. |
| `internal/gitlab` | Minimal GitLab REST v4 client (`PRIVATE-TOKEN`, `X-Next-Page` pagination). |
| `internal/stats` | Pure functions: events and projects in, contract `Stats` out. |
| `internal/server` | HTTP handlers, cache with shared in-flight fetches, CORS, access log, fetch orchestration, embedded `openapi.yml`, Scalar `/docs`. |
| `ROADMAP.md` | Task tracking (see `CLAUDE.md`). Plan: `../.agents/plans/001-gitlab-wrapped-api-and-web.md`. |

## Commands

```sh
go test ./... && go vet ./...     # unit tests use httptest, no network
go test -race ./internal/server/...
go run ./cmd/server               # needs GITLAB_URL and GITLAB_WRAPPED_TOKEN
docker build -t gitlab-wrapped-api .
bunx @redocly/cli lint internal/server/openapi.yml
```

## Conventions

- Go 1.26, stdlib `net/http` with method patterns. Only runtime dependency: `github.com/rs/zerolog`.
  No router, no GitLab SDK, no `x/sync`.
- The JSON contract (keys in `internal/stats/stats.go`, schema in `internal/server/openapi.yml`)
  is shared with `gitlab-wrapped-web`. Never rename keys. Arrays are never `null`.
  Change the struct and the spec together.
- Match GitLab `action_name` with prefix checks (`pushed*`, `commented*`); the live strings are
  listed in the plan FAQ Q1.
- Logs: JSON via `github.com/rs/zerolog/log`, snake_case fields, an `event` field on every line,
  one `http_request` line per request. Never log the token or query strings.
- Errors to clients are always `{"error": "..."}`; status mapping lives in `writeFetchError`.
- Dockerfile: multi-stage, pinned public tags, `debian:trixie-slim` runtime, non-root.
- Commits: Conventional Commits. Never push without the user asking.
- Never write a GitLab token to a file. For a live smoke test:
  `direnv exec . sh -c 'GITLAB_URL=https://gitlab.com GITLAB_WRAPPED_TOKEN="$GITLAB_TOKEN" go run ./cmd/server'`.

# gitlab-wrapped-api

A small Go service that summarises one GitLab user's activity for a year,
Spotify-Wrapped style. It works against gitlab.com or any self-managed GitLab
instance. The companion web app (`gitlab-wrapped-web`) turns the response into
a story.

## Endpoints

| Method | Path | Description |
| -------- | ------ | ------------- |
| GET | `/api/stats?username=<username>` | Yearly stats for one user (JSON). |
| GET | `/healthz` | Liveness check, returns `{"status":"ok"}`. |
| GET | `/openapi.yml` | OpenAPI 3.1 spec. |
| GET | `/docs` | Interactive API reference (Scalar). |

Errors are always `{"error": "<message>"}`:

| Status | When |
| -------- | ------ |
| 400 | `username` missing or invalid. |
| 404 | User not found, or blocked, banned, or deactivated. |
| 405 | Method other than GET or HEAD. |
| 502 | GitLab returned an unexpected error. |
| 503 | GitLab rate limit (429); `Retry-After` is passed on when present. |
| 504 | Collecting the stats took more than 60 seconds. |

A private profile or a quiet year both return 200 with zero values. Results
are cached in memory for 15 minutes per username (case-insensitive).

See `/docs` or [`internal/server/openapi.yml`](internal/server/openapi.yml) for
the response schema.

## Configuration

- `GITLAB_URL` (required, no default): Base URL of the GitLab instance, e.g.
  `https://gitlab.com`.
- `GITLAB_WRAPPED_TOKEN` (required, no default): Personal access token used for
  every GitLab call.
- `GITLAB_WRAPPED_YEAR` (optional, default: current year): Year to summarise,
  from 2011 to the current year.
- `PORT` (optional, default: `8080`): Listen port.
- `CORS_ALLOWED_ORIGINS` (optional, default: `*`): Comma-separated origins
  allowed to call the API.
- `LOG_LEVEL` (optional, default: `info`): `debug`, `info`, `warn`, or `error`.
- `LOG_FILE` (optional, no default): Also append JSON logs to this file. Logs
  always go to stdout.

The service refuses to start when a required variable is missing or the year is
out of range.

### Token and visibility

**Anyone who can reach this API can see whatever the configured token can
see.** Every number, project name, and link in the response comes from the
token's access, private projects included. Use a dedicated bot user's PAT with
the `read_api` and `read_user` scopes, never an admin token, and give the bot
only the memberships you are fine exposing.

The token is never logged or returned.

## How the numbers are counted

- Days run from January 1 to December 31 (or today, for the current year), in
  UTC.
- `contributionCount` counts every event that day except project transfers.
- `totalCommits` sums the commit counts of push events. Bulk pushes over
  GitLab's push-event limit report 0 commits, so they add nothing.
- `mergeRequests.opened` and `issues.opened` also count reopens, because GitLab
  reports both as `opened`. Issues include work items.
- `comments` counts comments on any target.
- `starsEarned` sums all-time stars of the user's personal-namespace projects.
- `topLanguages` weights the languages of projects the user pushed to by the
  square root of the commits there. Below 3 commits it falls back to the top
  language of the user's 20 most recently active personal projects.

**GitLab deletes user events older than 3 years**, so older years come back
empty or partial.

## Run locally

```sh
cp .env.example .env   # fill in GITLAB_WRAPPED_TOKEN
set -a; . ./.env; set +a
go run ./cmd/server
curl 'localhost:8080/api/stats?username=<username>'
```

## Run with Docker

```sh
docker build -t gitlab-wrapped-api .
docker run --rm --env-file .env -p 8080:8080 gitlab-wrapped-api
# or
docker compose up --build
```

The image runs as a non-root user (UID 10001) on `debian:trixie-slim`.

### Custom CA for an internal GitLab

If your GitLab uses a certificate from a private CA, mount the CA and list its
directory in `SSL_CERT_DIR`. Go then trusts the system bundle plus every PEM
file in those directories, with no root step needed in the container:

```sh
docker run --rm --env-file .env -p 8080:8080 \
  -v /path/to/my-ca.crt:/usr/local/share/ca-certificates/my-ca.crt:ro \
  -e SSL_CERT_DIR=/etc/ssl/certs:/usr/local/share/ca-certificates \
  gitlab-wrapped-api
```

Alternatively, set `SSL_CERT_FILE` to one PEM bundle that contains both the
public roots and your CA.

## Development

```sh
go test ./... && go vet ./...
```

The unit tests use a fake GitLab (`httptest`) and need no network or token.

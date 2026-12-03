# Project Roadmap

## Milestones
- 001-gitlab-wrapped-api-and-web: Go stats API (plan: `../.agents/plans/001-gitlab-wrapped-api-and-web.md`)

## In Progress

## Up Next
- [ ] Task 7: Containerize the API and write its README [milestone: 001]

## Backlog

## Blocked
- [!] Task 6: Write OpenAPI spec and Scalar docs page [milestone: 001] ⛔ Reason: `bunx @redocly/cli lint internal/server/openapi.yml` was denied by the agent permission classifier; spec is committed, the server test and `curl /docs` checks pass. Run the lint manually to close.

## Completed
- [x] Task 5: Add HTTP handlers, cache, CORS, and orchestration [milestone: 001] ✅ 2026-12-04
- [x] Task 4: Implement stats computation (pure functions) [milestone: 001] ✅ 2026-12-04
- [x] Task 3: Implement GitLab REST client [milestone: 001] ✅ 2026-12-04
- [x] Task 2: Scaffold Go module, config, and server skeleton [milestone: 001] ✅ 2026-12-04
- [x] Task 1: Init both repos with tracking and tooling [milestone: 001] ✅ 2026-12-04

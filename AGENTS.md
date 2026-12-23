# HiveOps engineering instructions

Read README.md, ROADMAP.md and docs/FEATURE_PARITY.md before changing behavior. The user brief is in docs/PROJECT_BRIEF.md. The docs folder is private and ignored by Git, so it is missing from a fresh clone: do not commit it, and do not link to it from README, the changelog, code or the website.

- Go modular monolith; Vue 3 + TypeScript + Tailwind, embedded in the executable.
- Maintain SQLite, PostgreSQL, MySQL and MariaDB behavior. Do not claim compatibility with a provider unless its real integration tests passed.
- Inspect original ARN/IW4x source before implementing compatibility. Never invent event fields, dvars, scoring rules or migration mappings.
- Preserve all source data. Migration sources and game logs are read-only. No production cutover or mutating production game commands without explicit administrator authorization.
- Default to shadow mode. Bounded queues, contexts, timeouts and explicit shutdown ownership are required.
- Game logs, usernames, SQL sources and packet contents are untrusted. Never log credentials or expose password hashes.
- No fake metrics, fabricated player counts, placeholder claims or marking simulator compatibility as real-world validation.
- Use gofmt, go test ./..., go vet ./..., frontend type checking/build and frontend tests. Run race detection on a supported toolchain; CI provides Linux CGO for it.
- Frontend distribution files are committed so ordinary Go builds work from a checkout. Rebuild them after UI changes.
- Keep docs/CHECKLIST.md current with completed checks, remaining work and exact next steps.

No live deployments, production databases or sibling repositories may be modified as part of routine development.

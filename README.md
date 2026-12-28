# HiveOps

**Modern game server administration.** A HiveSoftware project.

HiveOps is an early development implementation of a self-hosted Go application with an embedded Vue 3 interface. It is not yet an IW4MAdmin replacement or ready for production cutover.

Implemented today:

- Optional strict application JSON, environment overrides, protected secret-file references and offline `--check-config` validation.
- SQLite snapshot backup, integrity/checksum verification and restoration into a new directory, with disposable recovery drills.
- SQLite default storage, plus PostgreSQL, MySQL and MariaDB drivers and schema migrations.
- Local first-owner setup/recovery, signed-in password changes, bcrypt passwords, hashed sessions, login throttling and enforced viewer/moderator/admin/owner permissions.
- Persistent server registration, editing and removal with transactional audit records.
- Owner-managed staff accounts, automatic session revocation on account removal, and an admin/owner audit viewer.
- Owner-managed per-server viewing, management and RCON grants with role ceilings, default denial and session revocation.
- Read-only IW4x information queries through bounded background workers; cached status, map and query timestamps in the interface.
- Resumable local log snapshot import with atomic event/checkpoint commits, bounded memory, raw-byte preservation and changed-source detection.
- Continuous local log following with persistent file identity, generation changes, rotation draining and restart recovery.
- Optional authenticated read-only log relay for separate-machine installations, sharing the same capture/checkpoint pipeline; guided server/RCON/chat setup.
- Durable event processing with transactional acknowledgements, player identity/alias observations, and searchable player directory.
- Staff player profiles and alias search scoped to assigned servers, with per-server names/counts and resumable historical attribution.
- Private player connection history, measured session duration, per-server playtime and match presence derived from the log's game clock, scoped to assigned servers; a lower bound, not ARN playtime parity.
- Warnings, kicks, temporary and permanent bans, ban lifting and penalty history, with a separate per-server Moderate grant and enforcement when banned players return. Recorded but not sent in the default shadow mode.
- In-game chat commands with a changeable prefix, names and ranks, in-game staff ranks, player reports, mutes, suspicious-player flags and one-time login codes. Off on every server until an owner enables them, and only recorded in shadow mode.
- Optional checks on joining and chatting players: IP address history, ban evasion, banned ranges, VPNs, names, reserved slots and a word filter, plus staff notes and ban announcements. All off until an owner enables them, and only recorded in shadow mode.
- Timed, welcome, streak and offline messages, alerts for servers that are lost or look frozen, dated website announcements, an online staff board and optional Discord webhooks. Game messages and Discord are off until an owner sets them up, and shadow mode sends nothing to a game server.
- Two-factor login, adjustable permissions for each role, a searchable audit log, an address allowlist, built-in HTTPS and read-only API keys.
- Your own website name, logo, colours and themes, festive looks such as snow or Halloween, an about page, server banners, four languages, player tags, chat search and a settings page.
- One search bar for the whole website, limited to what the reader's role and server grants allow; visitors find published players and servers.
- A leaderboard and player statistics: kills, deaths, K/D, streaks, weapons, hit locations and personal bests from the game log; wins, losses and accuracy with the game script.
- An optional script for IW4x servers with teleport and other in-game admin commands, a live radar, a 3D live match, cheat detection and the log delay. Off until an owner enables it for a server, and hardly tried in the real game yet.
- Optional plugins: your own text commands such as `!discord` come with HiveOps, and other plugins are added as a file that an owner approves. Each is off until an owner turns it on for a server.
- Update scripts for Windows and Linux that check, back up and can put the old program back.
- Authenticated live activity via bounded SSE streams, processing counters and collection diagnostics.
- Public server/player pagination with shareable page/search URLs and profile return links; totals respect publication settings.
- Owner-managed per-server public visibility with separate chat, roster, Join and profile controls; new servers start private.
- ARN-style public community webfront with map banners, IW4x Join links, chat/recent activity, real population-history graphs, name search and shareable observed-player profiles; staff tools retain authentication.
- Normalisation of verified join, quit, team, kill, match and Bot Warfare diagnostic records. This is not ARN scoring parity.
- Typed IW4x RCON console, signed/password transports, encrypted credentials and bounded priority scheduling; shadow mode remains the default.
- Current-match player tables with score/ping from owner-enabled read-only status polling and K/D from an observed live-log match baseline.
- HivePanel-style dark/light themes, self-hosted Instrument Sans, responsive sidebar/dashboard, server inventory and source record inspection.
- Supplied 62-image map gallery bundled by default, shared friendly map names/aliases and historical map-aware graph tooltips.

Local contracts and disposable native backup/restore drills passed for SQLite, PostgreSQL 17.11, MySQL 8.4.7 and MariaDB 11.4.13. External-engine checks used Linux Docker containers from Windows; production deployment, other versions and CI results are not implied.

Concurrent-write snapshot consistency also passed on all four engines with a bounded synthetic workload. Repeat with `./scripts/Verify-ConcurrentBackup.ps1`.

SQLite destination-space exhaustion and mid-copy cancellation checks passed, including real CLI failure exits, cleanup, unchanged source/bundle and successful retry. Repeat with `./scripts/Verify-StorageFailures.ps1`.

## Install

You need [Git](https://git-scm.com). The installer downloads Go by itself to build HiveOps, uses SQLite, asks for your owner account and starts HiveOps in shadow mode, where it only watches your game servers.

**Linux** with systemd (x86-64 or ARM64):

```bash
git clone https://github.com/HiveDevelopment/HiveOps.git
cd HiveOps
sudo bash install.sh
```

HiveOps then runs as a service with an account of its own. Settings and data are in `/opt/hiveops`.

**Windows**, in PowerShell:

```powershell
git clone https://github.com/HiveDevelopment/HiveOps.git
cd HiveOps
.\install.cmd
```

Settings and data stay in that folder. HiveOps runs in a window of its own; add `-StartWithWindows` to start it whenever you sign in.

Then open <http://127.0.0.1:8080>, choose **Staff sign in** and add your servers. To follow a game log, add it to `log-sources.json` as [described below](#follow-live-logs) and restart HiveOps.

**Update** on either system: stop HiveOps on Windows, then run `git pull` and the same install command again. It backs up a SQLite database and the old program first.

More options, such as another port: `bash install.sh --help`, or the top of `install.ps1`. To move an existing SQLite installation to a Linux computer, stop it, make a copy with `--backup-sqlite FOLDER`, put its `credentials.key` into that folder and run `sudo bash install.sh --restore FOLDER`. For Docker, see [below](#development-and-verification).

## Build it yourself

Requires Go 1.27.5 or newer. Compiled frontend assets are included. No Node runtime or external database is required to run a SQLite installation.

```powershell
go build -o bin/hiveops.exe ./cmd/hiveops
./bin/hiveops.exe --setup-admin --username admin
./bin/hiveops.exe
```

On Linux, build to `bin/hiveops` and run `./bin/hiveops`. Setup reads a 12–72-byte password with hidden terminal input and confirmation, or one line from redirected standard input. Setup refuses to run once any user exists. No default password is shipped.

For file-based startup, copy [hiveops.example.json](hiveops.example.json) to `hiveops.json` in the folder you start HiveOps from. Setup, recovery, imports and normal startup all read it by themselves; `--config <file>` names another file, and environment settings win over both. `--check-config` validates settings and file references without opening a database. Shadow mode defaults to true with either configuration method.

Forgotten the admin password? Run `./bin/hiveops.exe --reset-password --username admin` from the installation directory with the same database environment as the application. It prompts locally and signs that account out everywhere. Signed-in staff can use the username menu → **My account** to change their own password.

Open <http://127.0.0.1:8080> for the public community pages; use **Staff sign in** for administration. Data is stored in `./data`. Registering a server starts read-only information polling on the next background round, within about 30 seconds for small deployments. `HIVEOPS_MONITORING=false` disables background information queries. RCON requests require separate credential setup and explicit staff submission. The public UI reads cached status and does not trigger game queries. Set `HIVEOPS_PUBLIC_WEB=false` for a staff-only installation.

## Choose a database

Choose settings through environment variables or an optional application JSON file before setup and startup.

| Provider | `HIVEOPS_DATABASE_PROVIDER` | `HIVEOPS_DATABASE_DSN` |
| --- | --- | --- |
| SQLite | `sqlite` | Leave unset; use `HIVEOPS_DATA_DIR` |
| PostgreSQL | `postgresql` | `postgres://hiveops:password@localhost:5432/hiveops?sslmode=verify-full` |
| MySQL | `mysql` | `hiveops:password@tcp(localhost:3306)/hiveops?tls=true` |
| MariaDB | `mariadb` | `hiveops:password@tcp(localhost:3306)/hiveops?tls=true` |

Create the external database and dedicated database account first. Migrations run on startup; the account needs DDL privileges. Changing the provider does **not** migrate existing data. One HiveOps application instance per database is currently supported. Back up before upgrades.

## Import a log snapshot

Copy a game log to a stable snapshot path, then use the server ID displayed beneath its name:

```powershell
./bin/hiveops.exe --import-log "D:/snapshots/games_mp.log" --server-id REGISTERED_SERVER_ID
```

The importer opens the source read-only. Repeating the command at the same path resumes from the last committed newline without duplicating records. A partial final line waits for a later run. Lines over 16 KiB stop the pending batch and leave its checkpoint unchanged. Unsupported lines are preserved as `Unparsed` events; source bytes are base64-encoded in each payload.

Use immutable snapshots. A changed/truncated checkpoint is rejected. Continuous ingestion is configured separately through `HIVEOPS_LOG_SOURCES_FILE`. Moving a snapshot to a new path, or importing records that were also followed live, can duplicate logical observations. Historical wall-clock reconstruction and import of IW4MAdmin plugin databases remain pending. To import IW4MAdmin itself, run `hiveops --import-iw4madmin <copied Database folder>`; it only shows a preview until you add `--apply`.

## Follow live logs

Create a JSON file containing `{"sources":[{"server_id":"REGISTERED_SERVER_ID","path":"D:/servers/iw4x/userraw/logs/games_mp.log"}]}` and set `HIVEOPS_LOG_SOURCES_FILE` to its path before starting HiveOps. The installers have already set up an empty `log-sources.json` for this. Sources start from the beginning on first use, resume committed offsets after restart, and retain rotated generations. The dashboard, player directory and live activity view update from collected records.

## Development and verification

```powershell
cd web
npm ci
npm run build
npm test
cd ..
go test ./...
go vet ./...
go build -o bin/hiveops.exe ./cmd/hiveops
```

Run `go test -race ./...` on a CGO-enabled toolchain. For disposable external database tests, set `HIVEOPS_TEST_POSTGRESQL_DSN`, `HIVEOPS_TEST_MYSQL_DSN` and/or `HIVEOPS_TEST_MARIADB_DSN` before `go test ./internal/database -v`. **The provider contract deletes HiveOps table contents in those explicitly configured test databases. Never use production DSNs.** Unconfigured provider tests report SKIP.

For a fresh container installation, run `docker compose build`, then `docker compose run --rm -T hiveops --setup-admin --username admin` with the password over standard input, then `docker compose up -d --wait`. Setup finishes before the HTTP instance starts. The image binds port 8080; Compose publishes it to loopback and keeps shadow true. External database services are optional and are not included in the default deployment.

A disposable full Compose installation/rebuilt-image replacement/backup/same-schema rollback rehearsal passed; repeat with `./scripts/Smoke-Compose.ps1` after building `hiveops-validation:local`.

The Linux AMD64 image passed disposable startup, health, login, read-only log/configuration mounts, SQLite backup, restart/recreation persistence and shutdown checks with default shadow mode. Repeat with `docker build --tag hiveops-validation:local .` then `./scripts/Smoke-Container.ps1`.

Application-image PostgreSQL 17.11/MySQL 8.4.7/MariaDB 11.4.13 connections and private read-only DSN/key volume checks also passed. Repeat with `./scripts/Verify-ContainerDatabases.ps1`; it creates only disposable databases and accepts no external DSNs.

Verified TLS connections and refusal of unknown/missing CAs, hostname mismatches and plaintext also passed for those three versions. Repeat with `./scripts/Verify-ContainerDatabases.ps1 -TLS`.

ARM64 execution validation: `./scripts/Verify-ARM64.ps1` builds the ARM64 image and executes its real ARM64 binary plus twelve functional suites under container-local QEMU. Lifecycle, persistence, backup and default shadow checks passed. This is emulated execution; native ARM64 hardware/CI remains unverified.

See the [roadmap](ROADMAP.md). Proposed license: AGPL-3.0; source provenance review and final licensing remain pending.

# Changelog

## 0.3.0-dev — unreleased

- Players in the 3D live match are soldiers holding the weapon they really use, with its attachments, taken from your own game files. Run `hiveops --map-drawings` again to get them; until then players stay simple shapes.
- Fixed the player list beside the 3D live match, which cut off large scores and scrolled sideways.
- The 3D live match and the live radar show bots too, marked as bots, even when bots are left out of player lists. Lists, counts and leaderboards follow the setting as before. The game script did not change.
- The Game script page no longer says “Not working” for every server in shadow mode. HiveOps does not ask the script anything there, and the page says so; the 3D live match has its own state and works in shadow mode.
- Every published server has a page of its own on the public website, such as `/servers/<id>`, opened from its card in the servers list, from the search and from its banner. It shows the 3D live match if the owner shows it, the players, chat and player history with the latest maps, and the leaderboard of that server if it publishes player profiles and no plugin stands in for the leaderboard. Links to these pages have a preview, and they are in the sitemap. The `/live/` links lead there.
- Owners can turn on the public 3D live match, with its delay, where they edit a server, beside the other things it publishes. It stays off until they do.
- Pages have plain addresses without `#`, such as `/leaderboard` and `/admin/servers`. They can be opened directly and refreshed. Links with `/#/` still work and turn into the new ones.
- Links to public pages show a title, a text and a picture in Discord and other chat programs, with the name, colour and logo of the website. Players, servers, the leaderboard and live matches get their own. They hold only what a visitor without an account can see, in the language of the website. Search engines get the same, plus `/robots.txt` and `/sitemap.xml`; staff pages and searches ask not to be listed.
- Owners can set a title for the website under Website settings, Name and look, such as “My Stats | My Community”. Browser tabs, search results and link previews use it; the name stays in the menu. Without one, they use the name as before.
- Links to public pages show a picture made for that page: the title of the website with its logo and colours, a player with their numbers, the first three of the leaderboard, or a server on its current map. The pictures show nothing that the page does not. Plugins can put their own numbers and lists on them.
- Plugin files need to be built again for this version (plugin interface 2). HiveOps refuses older ones with a message and shows its own pages meanwhile. A plugin can say what a link to its pages shows.
- Added installers: clone the repository and run `sudo bash install.sh` on Linux or `.\install.cmd` on Windows. They build HiveOps, create the settings, the key and the owner account, and start it in shadow mode. Running the same command after `git pull` updates it, with a backup first.
- Added a 3D live match: the map as lines with the players moving in it, their shots, the latest kills, scores and time left. Four cameras (around, follow, their eyes, automatic), full screen, and a player list to pick from. It is drawn in the website's own accent colour, with white and night vision as other looks. Staff who may see the live radar find it there as a second tab, without a delay. Owners can also show it on the public website for each server, 15 to 300 seconds late (60 by default) so it cannot be used to find opponents; the server and its player list must be published too. It needs game script version 4 with `set hiveops_live "1"` and a game log that HiveOps reads from a local file. It works in shadow mode, and positions are never stored. The maps are drawn from your own game files with `hiveops --map-drawings <game folder>`; HiveOps includes none. Tried with a simulated match only: the new script has not run in a game yet. No database change.
- The container image keeps temporary files in its data volume. With the read-only system of the Compose file there was no place for them, so importing an IW4MAdmin folder with a `-wal` file failed, and very large database sorts could.
- Website settings are split into tabs with their own links: Name and look, Festive look, About page, Players, Staff and roles, Updates and Settings file. The save button stays in view while something is not saved, a dot marks the tabs that hold it, and Undo changes goes back. The search also finds each tab. No database change.
- Festive looks for the website: winter with snow, Christmas, New Year, Valentine's Day, spring and Halloween. An owner picks one under Website settings, with a preview, or lets it follow the date; it starts off. It decorates on top of the name, logo, theme and colour, which stay as they are. Staff pages only get a small garland. Nothing moves for visitors whose device asks for less motion, and everybody else can stop the animation at the bottom of the community pages. The drawings are part of HiveOps. No database change.
- Plugins can now be added as files. Put a plugin's zip into the `plugins` folder in the data folder; it shows on the Plugins page, and nothing in it runs before an owner approves exactly that file. A changed file has to be approved again. Each plugin is a program of its own, so HiveOps carries on when one crashes. A plugin made for another HiveOps version, for another system or damaged is refused with the reason. A plugin is outside code with full access to the machine and the database, so approve only what you trust. Schema 24; back up before upgrading. Checked on Windows with SQLite only.
- The public player directory stays available with many visitors and a large history. HiveOps keeps the list in memory and renews it about once a minute while somebody looks at it, so a new player can take a moment to appear. Servers that no longer show their players disappear from it at once. The staff directory is faster too on SQLite, for up to 64 MB more memory.
- Plugins can stand in for the leaderboard and the player statistics with pages of their own. The HiveOps pages stay reachable, and come back when the plugin is turned off.
- `--plugin-command <plugin>` runs a command of an approved plugin, such as an import, while HiveOps is stopped.
- Public profiles now open for players who are only known from an imported leaderboard; they led to "profile not found".
- Game script version 3 also writes where both players were at each kill, when its statistics are on. It has not run in a real game yet.
- Owners can set their own logo and small icon under Website settings, and go back to the HiveOps ones. They appear on every page, the sign-in page and the browser tab. PNG, JPEG, WebP, GIF and SVG work; the browser turns each into a PNG first, and HiveOps draws it again before storing it, so no SVG or hidden content reaches visitors. Schema 22 holds them, so backups include them. Checked on SQLite only.
- The staff menu and the other buttons that open a page are real links now, so middle click, Ctrl+click and "open in new tab" work.
- Sections fade in as they scroll into view on the community pages, player statistics and the dashboard, unless the browser asks for less motion. Hover effects are the same everywhere: main buttons, menu entries, links and table rows that hardly changed or did not change now do, and disabled buttons no longer react.
- Added an import for an existing IW4MAdmin database: players with their earlier names, warnings, kicks, bans, mutes, flags, in-game ranks, staff notes and chat history. Chat keeps its original time and belongs to the player even when its server is not in HiveOps; it shows in the player's Chat tab and chat search, for staff only. Schema 20 holds it. Other accounts that IW4MAdmin blocks because of somebody's ban are banned too, each with its own record. Servers are matched by address or name. `--import-iw4madmin <copied Database folder>` only shows a preview; `--apply` imports. It reads a copy, never changes it, can be run again safely, and never undoes a decision made in HiveOps. Passwords are not read, and IP addresses are only compared to find those accounts, not stored. Tried with SQLite; reading IW4MAdmin from PostgreSQL, MySQL or MariaDB is untested.
- The IW4MAdmin import also takes over statistics: kills, deaths, headshots, melee kills, suicides, damage, hits, hit locations and weapons for each player on each paired server. They count on the leaderboard and in profiles, which say so. A later copy replaces them, and matches both programs followed are counted once. Best streaks, matches, wins, accuracy and headshots by weapon are not kept by IW4MAdmin and show as unknown; its skill ratings are not imported. Schema 21 holds the figures.
- The leaderboard and profiles stay fast with tens of thousands of players. Rankings are kept in memory and renewed about once a minute; before, they could answer "statistics unavailable" on a busy SQLite installation.
- HiveOps now reads `hiveops.json` from the folder it is started in by itself. `--config` and `HIVEOPS_CONFIG_FILE` still name another file, and environment settings still win.
- Added a top three above the public leaderboard and redesigned player profiles: ranks, map pictures, weapon icons, and only sections that have something to show. Colour codes such as `^:` no longer appear in public names.
- Fixed kills being counted twice after a start when the game log and the statistics file both contain them.
- Added schema-19 statistics: a leaderboard of every player, sortable by kills, deaths, K/D, best streak, wins, losses and accuracy, and statistics in public and staff profiles with recent matches, hit locations, weapons, killstreaks and personal bests. Kills and hits come from the game log; wins, losses, shots and called killstreaks need version 2 of the game script, whose statistics part has not run in a real game. The script can also write a file of its own for 64-bit IW4x versions, where the game log gets no kills. Replace an installed script with the new version.

- Added a search bar over the whole website, opened with its button, Ctrl+K (Cmd+K on a Mac) or `/`. Staff find pages, servers, players, chat, penalties, reports, chat commands and, as owner, staff accounts; everyone else finds published players, servers and public commands. The server leaves out whatever a role or server grant does not allow.

- Tidied the staff pages. Player names in reports, penalties, chat, cheat detection, protection, chat commands, ranks, the staff list, the dashboard and the audit log open that player's profile. A server's page now has tabs (Players, Penalties, Console, Game log) with their own links, and the game log records moved there from the server list. Live activity quotes public chat but not typed commands, and the audit log and console history use plain words. On a phone, tables show one card per row.

- Player profiles now open on their own page with a link that can be shared: who the player is, whether they are online or penalised, then tabs for penalties, staff notes, chat, sessions and IP addresses. The directory keeps its search on return. Names also lose the `^:` and `^;` colour codes.

- Bans and mutes now also reach players who return to a server whose log records no joins. HiveOps then reads the player list every 10 seconds, outside shadow mode only. Found and confirmed on a real IW4x r5510 server.

- Map starts are recognised on IW4x r5510, which writes `InitGame` without settings or a map name. Kills and deaths in the player list work there without the name; per-map history shows no map.

- xDefcon VPN lookups now stay below the service's free limit of 150 requests an hour, also across restarts, and pause for an hour when the service says there were too many. Players who cannot be checked are let in and checked later. VPN blocking is still off by default.

- Added schema-18 plugins: optional modules inside HiveOps with their own settings, chat commands, live log lines and background work, an owner page, `!plugins`, and a first plugin for owner-written text commands. Off per server by default. A failing plugin is stopped without stopping HiveOps. Tested against a loopback stand-in, not a real IW4x server. Added `Smoke-Plugins.ps1`.

- Added a schema-17 optional game script for IW4x (`hiveops.gsc`) with twelve in-game admin commands, a live radar, log delay and seven cheat checks that only record by default. Off per server, silent in shadow mode, and never installed by HiveOps. The script has not run in the real game; HiveOps was tested against a loopback stand-in. New commands give way to names an owner already uses. Added `Smoke-GameScript.ps1`.

- Added schema-16 website and staff features: two-factor login, adjustable role permissions, API keys, audit search, address allowlist, built-in HTTPS, a full RCON console, player and chat search, tags, Gravatar pictures, a staff list, own name and themes, an about page, server banners, four languages, editing the settings file, an update notice and update scripts. Everything that shows more or contacts another service is off by default, and shadow mode blocks the full console. Two connections read in the same millisecond are now listed with the open one first. Added `Smoke-Site.ps1`.

- Added schema-15 messages and alerts: timed messages with an optional RSS/Atom feed, welcome and streak messages, offline messages (`!om`, `!rm`), lost/restored/frozen server alerts with a notification bell, response times, a staff board, dated website announcements and encrypted Discord webhooks. Game messages are off by default and shadow mode sends none. Discord stays silent until an owner adds a channel, and a restored copy forgets its channels. Tested against loopback stand-ins, not a real IW4x server or Discord. Added `Smoke-Messages.ps1`.

- Added schema-14 player protection: IP address history with automatic deletion, ban-evasion links and unlinking, address range bans, VPN blocking from the operator's own list or xDefcon, blocked names, reserved slots, a word filter, staff notes, preset reasons and rule numbers, permanent-ban announcements and local country lookup. Six more chat commands. Every check is off by default, and shadow mode only records. No player address leaves HiveOps unless an owner chooses xDefcon. Tested against a loopback stand-in, not a real IW4x server. Added `Smoke-Protection.ps1` and the `maxminddb-golang` dependency.

- Added schema-13 in-game chat commands (44, off per server by default), in-game ranks by GUID, player reports with an optional automatic ban, mutes, suspicious-player flags, one-time codes for in-game and website login, a public command list, and in-game restart/quit. Only lines typed while a log is being followed can run. Shadow mode remains the default and only records them. Tested against a loopback stand-in, not a real IW4x server. Added `Smoke-ChatCommands.ps1`.

- Added schema-12 warnings, kicks, temporary/permanent bans, ban lifting, warning withdrawal and penalty history on player profiles and server pages. Added a per-server Moderate grant (off for existing accounts), status-verified removals and ban enforcement when players return through a live log. Shadow mode remains the default and sends nothing. Bans match GUID only; tested against a loopback stand-in, not a real IW4x server. Added `Smoke-Moderation.ps1`.

- Added schema-11 private player connection history, measured session duration, per-server playtime and match presence on server pages and player profiles. Durations come from the log's game clock; imports and parallel sources never add to totals, stale collection is shown as unconfirmed, and server grants apply before rows, names or totals. Restores close previously open connections. Added `Smoke-Sessions.ps1`. This is not ARN playtime or scoring parity; shadow remains the default.

- Added and executed isolated SQLite destination-exhaustion and mid-copy cancellation checks using a bounded tmpfs. Verified real ENOSPC, maintenance CLI failure exits, incomplete-output cleanup, unchanged source/bundle and successful shadow-only retry. Added repeatable tooling and CI coverage; physical storage/power-loss and external-tool exhaustion remain unverified.

- Added and executed bounded concurrent-write backup/restore drills for SQLite 3.54.1, PostgreSQL 17.11, MySQL 8.4.7 and MariaDB 11.4.13. Restores preserve complete transaction prefixes, immutable table fingerprints and source-only post-snapshot commits. Added repeatable tooling and CI coverage; shadow defaults stay unchanged. Large-data/storage-failure recovery remains unverified.

- Added native-stage cross-compilation for AMD64/ARM64 Docker images and explicit container-local ARM64 emulation tooling. The actual ARM64 binary passed lifecycle/persistence/backup/shadow checks and twelve ARM64 functional suites under QEMU. Added separate emulated/native CI definitions; native ARM64 hardware execution remains unverified. AMD64 runtime IDs/CA bundle stayed compatible and lifecycle/TLS regressions passed.

- Added real application-image TLS drills for PostgreSQL 17.11, MySQL 8.4.7 and MariaDB 11.4.13. Verified CA/hostname connections, rejected unknown/missing CAs, hostname mismatches and plaintext, preserved login/server data across restart and kept shadow enabled. Added `Verify-ContainerDatabases.ps1 -TLS`, CI coverage and configuration guidance.

- Added and executed real application-image PostgreSQL/MySQL/MariaDB connections through private read-only DSN/key volumes, with file-permission/missing/unreadable rejection, persisted login/history/settings, restart/checkpoint and shadow-policy checks. Added repeatable tooling/provider CI coverage and fixed disposable database readiness/DNS handling.
- Executed the Linux CGO race suite successfully in a disposable compiler container with the checkout read-only; external-provider Docker fixtures remain separately validated without race instrumentation.

- Added and executed a disposable full Compose installation, backup, rebuilt-image replacement and same-schema rollback rehearsal. Login/history/checkpoints survive replacement and normal down/up; Compose retains shadow true even over a false file setting. CI coverage and setup/upgrade guidance added; historical release migrations remain a separate validation gate.

- Validated the Linux AMD64 Docker image with disposable health/login/frontend/import/backup/restart/recreation/shutdown checks and default shadow mode. Added repeatable container smoke tooling and CI coverage; Compose now uses a read-only root filesystem alongside its persistent data volume.

- Added opt-in, Docker-owned PostgreSQL/MySQL/MariaDB native dump/restore drills and CI coverage. Real contracts and current-schema recovery passed locally on PostgreSQL 17.11, MySQL 8.4.7 and MariaDB 11.4.13, including table fingerprints, login/scopes, session/command reconciliation, separately retained credentials and checkpoint resume. Shadow stays enabled; production recovery remains unverified.

- Added SQLite database-only snapshot bundles, integrity/foreign-key/schema/count/checksum verification, and new-directory restoration with revoked sessions, cancelled/uncertain prior commands and a disabled shadow-mode rehearsal configuration. Disposable restore/upgrade/credential/checkpoint validation added.

- Added optional application JSON with environment precedence, config-relative paths, protected database/key-file references and offline `--check-config`. Strict bounded parsing rejects unknown/duplicate/invalid options without echoing secrets. Shadow remains true by default.

- Added public server/player pagination with publication-scoped totals, bounded API pages, shareable page/search links and profile return context. Existing array API clients remain supported. Shadow remains the default.

- Added schema-10 per-server publication controls for server cards, chat, rosters, Join links and profile observations. New servers are private; upgrades preserve existing server visibility. Public profiles now use only published source observations, and cached roster links honor current settings. Shadow remains the default.

- Added shareable admin and server detail/edit URLs with Back/Forward and sign-in destination preservation. Moved RCON connection settings into server Add/Edit and embedded the console/chat guidance in server pages. Added an existing-key Windows startup helper with explicit shadow mode.

- Added schema-9 attributed player observations, resumable background historical preparation, and staff profiles/alias search/counts limited to permitted servers. Names and aliases from unassigned servers cannot affect those views; shadow remains the default.

- Added schema-8 explicit per-server staff grants, role ceilings, scoped private activity/status/history/summaries/audits, queued RCON authorization checks, and transactional session revocation/auditing. Existing non-owners require owner-assigned grants after upgrade. The global player directory is owner-only until per-server attribution is implemented. Shadow remains the default.

- Added read-only authenticated remote game-log relay mode and HTTPS pull sources with resumable checkpoints/rotation recovery; chat collection works when HiveOps and IW4x run on separate machines.
- Server registration now opens connection setup, with an explicit read-only RCON status test and generated local/remote chat configuration. Shadow remains the default.

- Added hidden-input local account recovery (`--reset-password`), signed-in self password changes, atomic session revocation/auditing and stale-login protection. Shadow mode remains the default.

- Replaced all 62 map thumbnails with the user's supplied HD/Full HD artwork, preserving map IDs and labels.
- Applied the supplied HiveOps PNG logo throughout the app and used the supplied standalone icon for the favicon, touch icon and collapsed navigation.

- Bundled the supplied 62-map gallery with 67 verified game identifiers/aliases and shared friendly map labels.
- Added schema-v7 historical map metadata and graph point hover/touch/keyboard selection with a nearby tooltip, guide and marker. Existing history keeps unknown maps instead of receiving current-map guesses.

- Added owner-opted read-only current-match roster polling through the existing RCON scheduler, with game score/ping and GUID-associated observed K/D. Public tables preserve same-name identities and hide unknown/stale counts. Shadow remains the default.
- Added schema-v6 match generations/counts and subscription authorization, transactional replay/reset tests, strict/private status parsing, Linux roster tests and a native live-log/status smoke script.

- Added typed IW4x RCON status, announcements and map changes with default shadow enforcement, per-server control approval and explicit confirmation.
- Added signed rconSafe and explicitly acknowledged legacy transport, encrypted endpoint-bound credentials, protected key generators and schema-v4 command/configuration records.
- Added bounded priority scheduling, peer serialization, cancellation, dispatch-time permission checks and interrupted-command recovery without replay or automatic retries.
- Added a HivePanel-style RCON console with transient escaped responses and durable request metadata.
- Added a public community landing page, cached server cards, current-name player search and shareable observed-player profiles without login. Public JSON projections exclude administration data and raw identifiers.
- Expanded community cards to the supplied ARN layout: read-only map artwork, verified IW4x Join links, escaped public chat/activity, and schema-v5 population history with 1/6/24-hour graph views. Missing intervals remain gaps and no historical population is fabricated.
- Added loopback protocol/policy/lifecycle tests, public privacy-boundary tests and a reproducible native smoke script. Live game interoperability, external database results and race checks remain separate gates.

## 0.2.0-dev — unreleased

- Aligned the interface with HivePanel's orange/dark design, Instrument Sans, grouped sidebar, responsive panels and honeycomb HiveOps branding.
- Added continuous read-only local log following, persistent file identity/generations, rotation draining, partial-fragment preservation and restart recovery.
- Added schema-v3 upgrades with existing-event backfill, durable ordered outbox processing and atomic identity/alias projections.
- Added observed-player search, processing/collection diagnostics, real dashboard counters and authenticated SSE activity delivery.
- Added migration, rotation, rewrite, missing-file, transactional replay/rollback, stream revocation/limit and native live-ingestion smoke checks.

ARN scoring, full game sessions/matches, moderation, RCON and IW4MAdmin/plugin database migration remain pending.

## 0.1.0-dev — unreleased

- Added the Go/Vue application, database provider selection, owner setup, session authentication and audited server inventory.
- Added server editing, staff roles/account management, permission-denial tests, account session revocation and an audit viewer.
- Added bounded read-only IW4x information monitoring and simulator tests.
- Added crash-safe incremental snapshot ingestion, record normalisation and history inspection.
- Added provider contract tests, frontend tests, deployment files, CI and compatibility research notes.

This build has no production cutover, mutating RCON, ARN scoring, full migration or moderation implementation.

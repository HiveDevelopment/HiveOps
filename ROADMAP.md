# Development roadmap

Phases overlap while compatibility research continues.

| Phase | State | Remaining gate |
| --- | --- | --- |
| 0: Research | In progress | Complete source inventory, source hashes/licenses, real source DB copies, deployed IW4x version and baselines |
| 1: Foundation | Partially implemented; configuration, multi-provider restore/TLS/concurrent-snapshot drills, container/Compose and emulated ARM64 execution checked; password recovery, grants and profiles implemented | Native ARM64 hardware, historical/production-scale upgrades, storage-failure recovery and deployment validation |
| 2: Communication | Local/remote relay ingestion, guided server setup, typed RCON, bounded scheduling and read-only roster polling implemented; phase still partial | Real server rotation policies, remote TLS deployment/soak checks, deployed status variants and live protocol testing |
| 3: Players/moderation | Scoped profiles/aliases, historical attribution, identity directory, live delivery and log-derived sessions/playtime/match presence, warnings, kicks, bans, penalty history, mutes, flags, reports, in-game ranks, chat commands, notes, address history, ban-evasion/range/VPN/name/language checks reserved slots, automatic messages, server alerts, chat search, player tags, an optional game script (teleport, radar, cheat checks) and optional built-in plugins implemented | Running the game script on a real IW4x server, real deployed-log session and moderation validation, identity reconciliation |
| 4a: Plain statistics and leaderboard | Implemented, not tried in a real game | Run script version 2 on a real server; run the schema-19 contracts on the external databases |
| 4: Plugins as files | Approval by an owner, a program of its own for each plugin, own pages, tables, chat commands and command-line commands | Trial with a live server; the other database providers and Linux |
| 5: Native Map Rotation | Pending | File/config import, simulation, decisions, UI and ownership |
| 6: Bot Warfare | Diagnostic envelope parsing only | Typed format schemas, bot tracking/management, metrics and dashboards |
| 7: Public webfront/integrations | Paginated directories, server panels, publication controls, scoped public profiles, current-match tables, own branding, languages, banners and a read-only API implemented | Clean URLs, native ARN statistics/rankings, a Discord bot (webhook alerts are implemented), automation, HivePanel integration |
| 8: Migration | IW4MAdmin players, penalties, ranks, notes, chat and statistics import with a preview, tried on a copy of a real SQLite database; phase still partial | Import into a real installation, IW4MAdmin on other database engines, data of other plugins and cutover tooling |
| 9: Production readiness | Pending | Benchmarks, load/soak tests, security review, real-world shadow verification |

The existing frontend exposes implemented capabilities only. A completed foundation or simulator test is not a production compatibility claim.

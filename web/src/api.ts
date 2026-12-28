export class APIError extends Error {
  constructor(message: string, public status: number, public twoFactor = false) { super(message) }
}

export async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  const response = await fetch(`/api${path}`, {
    ...options,
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-HiveOps-Request': '1', ...options.headers },
  })
  if (!response.ok) {
    const body = await response.json().catch(() => ({}))
    throw new APIError(body.error || 'The request could not be completed.', response.status, body.two_factor === true)
  }
  return response.status === 204 ? undefined as T : response.json()
}

export interface User { id: string; username: string; role: string; permissions: string[]; two_factor: boolean; must_enroll: boolean }
export type StaffAccount = Pick<User, 'id' | 'username' | 'role' | 'two_factor'>
export const may = (user: User | null | undefined, permission: string) => !!user?.permissions.includes(permission)
export interface Tag { id: string; name: string; players: number }
export interface ChatMessage { id: string; server_id: string; server_name: string; player_id: string; name: string; message: string; observed_at: number; imported?: boolean }
export interface ChatContext { server_id: string; server_name: string; at: number; message_id?: string; messages: ChatMessage[] }
export interface StaffMember { player_id?: string; name: string; rank_name: string; servers: string[]; all_servers: boolean; hidden?: boolean; last_seen_at?: number }
export interface AuditRecord { id: string; actor_id: string; actor_name: string; action: string; target_id: string; target_name: string; created_at: number }
export interface Update { current: string; latest: string; url: string; newer: boolean; checked_at: number; error: string }
export interface SiteSettings { name: string; title: string; tagline: string; description: string; links: { title: string; url: string }[]; about: boolean; show_rules: boolean; public_staff: boolean; preset: string; accent: string; mode: string; lock_theme: boolean; festive: string; language: string; game_language: string; require_two_factor: boolean; roles: Record<string, Record<string, boolean>>; hide_bots: boolean; banners: boolean; pictures: boolean; update_check: boolean; update_repository: string }
export interface Choice { permission: string; label: string; text: string; ceiling: string[]; default: string[] }
export interface SiteOverview { settings: SiteSettings; presets: string[]; seasons: { id: string; from: string; to: string }[]; languages: string[]; choices: Choice[]; tags: Tag[]; update: Update; two_factor_available: boolean }
export interface HostOption { name: string; kind: 'bool' | 'int' | 'list' | 'string'; value: boolean | number | string[] | null; fixed?: string }
export interface HostSettings { available: boolean; options: HostOption[]; can_restart: boolean; https: boolean; shadow: boolean; your_address: string }
export interface AccountSecurity { two_factor: boolean; backup_codes_left: number; two_factor_available: boolean; two_factor_required: boolean; keys_allowed: boolean; keys: { id: string; name: string; created_at: number; last_used_at: number }[]; player_id: string; pictures: boolean }
export interface PublicAbout { description: string; links: { title: string; url: string }[]; rules: { server: string; rules: string[] }[]; staff: StaffMember[] }
export interface ServerAccess { server_id: string; manage: boolean; rcon_read: boolean; rcon_execute: boolean; moderate: boolean }
export interface GameServer { id: string; name: string; address: string; port: number; game: string; created_at: number; permissions?: ServerAccess }
export interface Diagnostics { database_provider: string; uptime_seconds: number; shadow_mode: boolean; game_monitoring: boolean; version: string; live_log_sources: number; event_processing?: { error?: string; player_history_error?: string; last_processed_at: number } }
export interface ServerState { status: string; checked_at: number; latency_ms: number; info?: Record<string, string> }
export interface GameEvent { id: string; kind: string; position: number; payload: string; ingested_at: number; sequence?: number; server_name?: string }
export interface Summary { processed: number; players: number | null; pending: number }
export interface LogSourceStatus { server_id: string; status: string; position: number; imported_this_run: number; updated_at: number; error?: string; stats_file?: LogSourceStatus }
export interface Player { id: string; game: string; guid: string; name: string; classification: string; first_observed_at: number; last_observed_at: number; observations: number; server_count?: number }

export interface PlayerAlias { name: string; first_observed_at: number; last_observed_at: number; observations: number }
export interface PlayerProfile { player: Player; aliases: PlayerAlias[]; servers: (PlayerAlias & { server_id: string; server_name: string })[]; aliases_limited: boolean; servers_limited: boolean; tags: Tag[]; rank_name: string; has_picture: boolean }

export interface PlayerSession { id: string; server_id: string; server_name: string; source_id: string; player_id: string; guid: string; name: string; slot: string; start_kind: string; started_at: number; last_observed_at: number; ended_at: number; end_reason: string; duration_seconds: number; live_source: boolean; state: string; current_match_id: string; current_map: string; match_count: number; match_seconds: number }
export interface SessionPage { items: PlayerSession[]; page: number; page_size: number; total: number; total_pages: number; has_next: boolean; servers: { server_id: string; server_name: string; session_count: number; seconds: number | null; reason?: string }[]; servers_limited: boolean }
export interface MatchPresence { match_id: string; map_name: string; team: string; first_observed_at: number; last_observed_at: number; duration_seconds: number }

export type PenaltyKind = 'warn' | 'kick' | 'tempban' | 'ban' | 'mute' | 'tempmute' | 'flag'
export interface Penalty { connected: boolean; id: string; server_id: string; server_name: string; all_servers: boolean; player_id: string; guid: string; name: string; kind: PenaltyKind; reason: string; automatic: boolean; actor_name: string; created_at: number; expires_at: number; lifted_at: number; lifted_name: string; lift_reason: string; active: boolean; can_lift: boolean; delivery: { state: string; detail: string; updated_at: number } }
export interface PenaltyPage { items: Penalty[]; page: number; page_size: number; total: number; total_pages: number; has_next: boolean; shadow_mode: boolean }

export interface CommandInfo { id: string; name: string; alias: string; syntax: string; description: string; rank: number; rank_name: string; default_rank: number; fixed_rank: boolean; disabled: boolean; only?: string[] }
export interface ChatHelp { prefix: string; broadcast_prefix: string; commands: CommandInfo[] }
export interface ChatServer { server_id: string; name: string; enabled: boolean; rules: string[] }
export interface ChatSettings { prefix: string; broadcast_prefix: string; require_login: boolean; website_codes: boolean; rules: string[]; reasons: { name: string; text: string }[]; commands: Record<string, { name: string; alias: string; rank: number; disabled: boolean }>; reports: { enabled: boolean; action: 'tempban' | 'ban'; threshold: number; minutes: number }; servers: ChatServer[] }
export interface Paged<T> { items: T[]; page: number; page_size: number; total: number; total_pages: number; has_next: boolean }
export interface ChatCommandRecord { id: string; server_id: string; server_name: string; player_id: string; name: string; command: string; arguments: string; state: string; detail: string; created_at: number; finished_at: number }
export interface Report { id: string; server_id: string; server_name: string; reporter_name: string; target_id: string; target_name: string; reason: string; created_at: number; cleared_at: number; cleared_name: string; can_clear: boolean }
export interface PlayerRank { player_id: string; guid: string; name: string; server_id: string; server_name: string; all_servers: boolean; rank: number; rank_name: string; masked: boolean; updated_name: string; updated_at: number }
export interface AccountLink { user_id: string; username: string; player_id: string; name: string; linked_at: number }

export interface PlayerNote { id: string; server_id: string; server_name: string; note: string; author_name: string; created_at: number }
export interface Exemption { player_id: string; name: string; kind: 'link' | 'vpn' | 'cheat'; server_id: string; server_name: string; all_servers: boolean; actor_name: string; created_at: number; can_change: boolean }
export interface PlayerConnections { addresses: { address: string; country: string; server_id: string; server_name: string; first_seen_at: number; last_seen_at: number }[]; related: { player_id: string; guid: string; name: string; server_name: string; last_seen_at: number }[]; linked_bans: { penalty_id: string; player_id: string; name: string; reason: string; server_id: string; server_name: string; created_at: number }[]; exemptions: Exemption[]; recording: boolean }
export interface AddressBan { id: string; server_id: string; server_name: string; all_servers: boolean; network: string; reason: string; actor_name: string; created_at: number; can_lift: boolean }
export interface ProtectionEvent { id: string; server_id: string; server_name: string; player_id: string; name: string; rule: string; detail: string; state: string; created_at: number }
export interface ProtectionSettings { addresses: { record: boolean; keep_days: number }; evasion: { enabled: boolean; match_days: number }; names: { enabled: boolean; min_length: number; blocked: string[] }; language: { enabled: boolean; names: boolean; warnings: number; words: string[] }; vpn: 'off' | 'list' | 'xdefcon'; announce_bans: boolean; servers: { server_id: string; name: string; enabled: boolean; reserved_slots: number }[] }
export interface ProtectionOverview { settings: ProtectionSettings; health: Record<string, { checked_at: number; error: string }>; vpn_list_loaded: boolean; country_file_loaded: boolean; shadow_mode: boolean }
export interface ServerAlert { id: string; server_id: string; server_name: string; kind: string; detail: string; created_at: number; resolved_at: number }
export interface AlertList { items: ServerAlert[]; total: number }
export interface ServerDelay { rcon: { ms: number; measured_at: number }; log: { ms: number; measured_at: number }; last_log_at: number }
export interface BoardPlayer { server_id: string; server_name: string; player_id: string; name: string; rank_name?: string; hidden?: boolean; reason?: string; since: number }
export interface StaffBoard { staff: BoardPlayer[]; flagged: BoardPlayer[]; reports: Report[]; open_reports: number }
export interface Announcement { id: string; server_id: string; server_name: string; all_servers: boolean; published: boolean; title: string; content: string; active: boolean; starts_at: number; ends_at: number; author_name: string; updated_at: number }
export type PublicAnnouncement = Pick<Announcement, 'id' | 'server_name' | 'title' | 'content' | 'updated_at'>
export interface Streak { count: number; text: string }
export interface MessageSettings { timed: { seconds: number; messages: string[]; feed_url: string; feed_items: number }; welcome: { player: string; everyone: string; staff: string; flagged: boolean }; streaks: { kills: Streak[]; deaths: Streak[]; suicide: string }; alerts: { connection: boolean; failed_checks: number; frozen_hours: number }; servers: { server_id: string; name: string; enabled: boolean; messages: string[] }[] }
export interface DiscordChannel { id: string; server_id: string; server_name: string; all_servers: boolean; name: string; topics: string[] }
export interface MessageOverview { settings: MessageSettings; health: Record<string, string>; feed: { items: number; fetched_at: number; error: string } | null; channels: DiscordChannel[]; sent: Record<string, { at: number; error: string }>; key_loaded: boolean; country_file_loaded: boolean; monitoring: boolean; shadow_mode: boolean }
export interface PenaltyReasons { presets: { name: string; text: string }[]; rules: string[]; servers: Record<string, string[]> }
export interface PluginField { key: string; label: string; help: string; kind: 'text' | 'number' | 'switch' | 'choice' | 'list'; default: unknown; min: number; max: number; options?: { value: string; label: string }[]; fields?: PluginField[] }
export interface PluginState { id: string; name: string; version: string; author: string; text: string; fields: PluginField[]; settings: Record<string, any>; servers: string[]; running: boolean; problem: string; dropped: number; hidden: string[]; file: boolean }
export interface PluginOverview { plugins: PluginState[]; servers: { id: string; name: string }[]; shadow_mode: boolean; folder: string; files: PluginFile[] }
/** A plugin file that does not run: it waits for an owner, or has a problem. */
export interface PluginFile { file: string; id: string; name: string; version: string; author: string; text: string; sha256: string; update: boolean; problem: string }
export interface ScriptOverview { settings: { action: 'record' | 'flag' | 'ban'; checks: Record<string, boolean>; live: Record<string, { public: boolean; delay: number }>; servers: { server_id: string; name: string; enabled: boolean; detection: boolean }[] }; live_health: Record<string, { read_at: number; detail: string }>; health: Record<string, { checked_at: number; version: string; error: string }>; shadow_mode: boolean }
export interface Detection { id: string; server_id: string; server_name: string; player_id: string; name: string; check: string; verdict: 'flag' | 'ban'; value: number; hits: number; location: string; evidence: { weapon: string; location: string; kill: boolean; distance: number; snap: number; offset: number }[]; state: string; created_at: number }
export interface RadarArea { west: number; east: number; north: number; south: number; left: number; right: number; top: number; bottom: number; rotation: number; center_x: number; center_y: number; scale: number }
export interface RadarPlayer { slot: number; player_id: string; name: string; bot?: boolean; team: string; x: number; y: number; yaw: number; alive: boolean; kills: number; deaths: number; score: number; weapon: string }
export interface Radar { state: 'waiting' | 'live' | 'stale' | 'error'; detail: string; map: string; area: RadarArea | null; updated_at: number; players: RadarPlayer[] }
export interface LivePlayer { slot: number; player_id?: string; name: string; bot?: boolean; team: string; kills: number; deaths: number; score: number; weapon: string }
export interface LiveKill { time: number; attacker: number; victim: number; weapon: string; headshot: boolean }
/** One second of a match. A person in a frame is slot, x, y, z, yaw, pitch and flags: 1 crouching, 2 lying, 4 aiming, 8 fired. */
export interface LiveSecond { id: number; match: string; map: string; game_type: string; team_based: boolean; time: number; allies: number; axis: number; left: number; players: LivePlayer[]; frames: { time: number; players: [number, number, number, number, number, number, number][] }[]; kills: LiveKill[] }
export interface LiveMatch { name?: string; state: 'waiting' | 'live' | 'stale' | 'error'; detail: string; delay: number; seconds: LiveSecond[] }

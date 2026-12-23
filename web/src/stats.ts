export interface StatTotals { kills: number; deaths: number; kd: number; best_streak: number; wins: number | null; losses: number | null; draws: number | null; accuracy: number | null; matches: number }
export interface LeaderboardRow extends StatTotals { rank: number; id: string; name: string; last_at: number; qualified: boolean }
export interface StatServer { id: string; name: string }
export interface LeaderboardPage { items: LeaderboardRow[]; page: number; page_size: number; total: number; total_pages: number; has_next: boolean; servers: StatServer[]; has_results: boolean; has_accuracy: boolean }
export interface WeaponStat { weapon: string; kills: number; killed_by: number; headshots: number | null; hits: number; damage: number; shots: number | null; accuracy: number | null }
export interface HitStat { location: string; hits: number; damage: number }
export interface MatchStat { map: string; game_type: string; kills: number; deaths: number; best_streak: number; result: '' | 'win' | 'loss' | 'draw'; at: number }
export interface MapStat { map: string; game_type: string; matches: number; kills: number; deaths: number; best_kills: number; best_streak: number; wins: number; losses: number; kills_record: boolean; streak_record: boolean }
export interface PlayerStats extends StatTotals { found: boolean; suicides: number; headshots: number; melee: number; damage: number; hits: number; shots: number | null; first_at: number; last_at: number; servers: StatServer[]; weapons: WeaponStat[]; locations: HitStat[]; killstreaks: { streak: string; used: number }[]; maps: MapStat[]; recent: MatchStat[]; players: number; ranks: { sort: Sort; rank: number }[]; imported_until?: number }

export const sorts = ['kills', 'deaths', 'kd', 'streak', 'wins', 'losses', 'accuracy'] as const
export type Sort = typeof sorts[number]
export interface Board { sort: Sort; ascending: boolean; page: number; search: string; server: string }
export const firstBoard: Board = { sort: 'kills', ascending: false, page: 1, search: '', server: '' }

/** Anything unknown in the address falls back to the first page of the usual order. */
export function parseBoard(hash: string): Board {
  const q = new URLSearchParams(hash.split('?')[1] || ''), sort = sorts.find(s => s === q.get('sort')), page = q.get('page') || ''
  return { sort: sort || 'kills', ascending: q.get('order') === 'asc', page: /^[1-9][0-9]{0,4}$/.test(page) ? Number(page) : 1, search: (q.get('q') || '').slice(0, 128), server: (q.get('server') || '').slice(0, 64) }
}
export function boardURL(base: string, b: Board): string {
  const q = new URLSearchParams()
  if (b.sort !== 'kills') q.set('sort', b.sort)
  if (b.ascending) q.set('order', 'asc')
  if (b.page > 1) q.set('page', String(b.page))
  if (b.search) q.set('q', b.search)
  if (b.server) q.set('server', b.server)
  const text = q.toString()
  return text ? `${base}?${text}` : base
}
export function boardQuery(b: Board, size: number): string {
  const q = new URLSearchParams({ sort: b.sort, order: b.ascending ? 'asc' : 'desc', page: String(b.page), page_size: String(size) })
  if (b.search) q.set('q', b.search)
  if (b.server) q.set('server_id', b.server)
  return q.toString()
}
/** A second click on the same column turns the order around. */
export const sortBy = (b: Board, sort: Sort): Board => ({ ...b, sort, ascending: b.sort === sort && !b.ascending, page: 1 })

export const ratio = (n: number) => n.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })
export const percent = (n: number | null) => n === null ? '—' : `${n.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}%`
export const amount = (n: number | null) => n === null ? '—' : n.toLocaleString()
/** Whoever has a kill had a streak and a match. Without one, nobody kept count. */
export const counted = (n: number, kills: number) => n || !kills ? n : null

const gameTypes: Record<string, string> = { arena: 'Arena', ctf: 'Capture the Flag', dd: 'Demolition', dm: 'Free-for-all', dom: 'Domination', gtnw: 'Global Thermo-Nuclear War', koth: 'Headquarters', oneflag: 'One-Flag CTF', sab: 'Sabotage', sd: 'Search & Destroy', war: 'Team Deathmatch' }
export const gameType = (id: string) => gameTypes[id] || id.toUpperCase()

// Weapon and attachment names follow IW4MAdmin (MIT licence, Copyright (c) RaidMax)
// and the game's own menus.
const weapons: Record<string, string> = {
  m4: 'M4A1', m16: 'M16A4', ak47: 'AK-47', ak47classic: 'AK-47 Classic', fn2000: 'F2000', masada: 'ACR', famas: 'FAMAS', fal: 'FAL', scar: 'SCAR-H', tavor: 'TAR-21', mp44: 'MP44',
  mp5k: 'MP5K', mp5: 'MP5', ump45: 'UMP45', kriss: 'Vector', uzi: 'Mini-Uzi', p90: 'P90', ak74u: 'AK-74u', peacekeeper: 'Peacekeeper',
  rpd: 'RPD', sa80: 'L86 LSW', mg4: 'MG4', aug: 'AUG HBAR', m240: 'M240', cheytac: 'Intervention', barrett: 'Barrett .50cal', wa2000: 'WA2000', m21: 'M21 EBR', m40a3: 'M40A3', dragunov: 'Dragunov',
  pp2000: 'PP2000', glock: 'G18', beretta393: 'M93 Raffica', tmp: 'TMP', usp: 'USP .45', beretta: 'M9', coltanaconda: '.44 Magnum', deserteagle: 'Desert Eagle', deserteaglegold: 'Gold Desert Eagle',
  spas12: 'SPAS-12', aa12: 'AA-12', striker: 'Striker', ranger: 'Ranger', m1014: 'M1014', model1887: 'Model 1887',
  at4: 'AT4-HS', m79: 'Thumper', rpg: 'RPG-7', javelin: 'Javelin', stinger: 'Stinger', riotshield: 'Riot Shield',
  frag_grenade: 'Frag', frag_grenade_short: 'Martyrdom', semtex: 'Semtex', claymore: 'Claymore', c4: 'C4', throwingknife: 'Throwing Knife', concussion_grenade: 'Stun', flash_grenade: 'Flashbang', smoke_grenade: 'Smoke',
  destructible_car: 'Exploding car', barrel: 'Exploding barrel', turret_minigun: 'Mounted minigun',
}
const attachments: Record<string, string> = { acog: 'ACOG Sight', eotech: 'Holographic Sight', reflex: 'Red Dot Sight', thermal: 'Thermal', fmj: 'FMJ', gl: 'Grenade Launcher', heartbeat: 'Heartbeat Sensor', rof: 'Rapid Fire', xmags: 'Extended Mags', silencer: 'Silencer', akimbo: 'Akimbo', grip: 'Grip', tactical: 'Tactical Knife', shotgun: 'Shotgun' }
const classes: Record<string, string> = Object.fromEntries(Object.entries({
  'Assault rifle': 'm4 m16 ak47 ak47classic fn2000 masada famas fal scar tavor mp44', SMG: 'mp5k mp5 ump45 kriss uzi p90 ak74u peacekeeper', LMG: 'rpd sa80 mg4 aug m240',
  'Sniper rifle': 'cheytac barrett wa2000 m21 m40a3 dragunov', 'Machine pistol': 'pp2000 glock beretta393 tmp', Pistol: 'usp beretta coltanaconda deserteagle deserteaglegold',
  Shotgun: 'spas12 aa12 striker ranger m1014 model1887', Launcher: 'at4 m79 rpg javelin stinger', Equipment: 'riotshield frag_grenade frag_grenade_short semtex claymore c4 throwingknife concussion_grenade flash_grenade smoke_grenade',
}).flatMap(([name, list]) => list.split(' ').map(id => [id, name])))
export const weaponClasses = [...new Set(Object.values(classes)), 'Other']
export const weaponClass = (base: string) => classes[base] || 'Other'
const byLength = Object.keys(weapons).sort((a, b) => b.length - a.length)

export interface Weapon { base: string; name: string; attachments: string[] }
export function describeWeapon(id: string): Weapon {
  let code = id.toLowerCase().replace(/_mp$/, '')
  // The game names the launcher under a rifle as a weapon of its own.
  const launcher = /^(gl|m203|gp25)_/.exec(code)
  if (launcher) code = code.slice(launcher[0].length)
  const base = byLength.find(w => code === w || code.startsWith(`${w}_`))
  if (!base) return { base: code, name: code.replaceAll('_', ' ') || id, attachments: launcher ? [attachments.gl!] : [] }
  const parts = code.slice(base.length).split('_').filter(p => p && p !== 'attach')
  const names = [...new Set([...(launcher ? ['gl'] : []), ...parts])].map(p => attachments[p] || p)
  return { base, name: weapons[base]!, attachments: names }
}

const streaks: Record<string, string> = { uav: 'UAV', counter_uav: 'Counter-UAV', airdrop: 'Care Package', airdrop_mega: 'Emergency Airdrop', sentry: 'Sentry Gun', predator_missile: 'Predator Missile', precision_airstrike: 'Precision Airstrike', harrier_airstrike: 'Harrier Strike', helicopter: 'Attack Helicopter', helicopter_flares: 'Pave Low', helicopter_minigun: 'Chopper Gunner', stealth_airstrike: 'Stealth Bomber', ac130: 'AC130', emp: 'EMP', nuke: 'Tactical Nuke' }
// The sentry gun arrives by air, so calling it in and placing it are one thing here.
const sameStreak: Record<string, string> = { airdrop_sentry_minigun: 'sentry' }
const streakWeapons: [RegExp, string][] = [
  [/^(killstreak_predator_missile|remotemissile_projectile)_mp$/, 'predator_missile'], [/^ac130_(105|40|25)mm_mp$/, 'ac130'], [/^cobra_player_minigun_mp$/, 'helicopter_minigun'], [/^cobra_(20mm|ffar)_mp$/, 'helicopter'],
  [/^pavelow_minigun_mp$/, 'helicopter_flares'], [/^harrier_(20mm|missile|ffar)_mp$/, 'harrier_airstrike'], [/^stealth_bomb_mp$/, 'stealth_airstrike'], [/^artillery_mp$/, 'precision_airstrike'],
  [/^sentry_minigun_mp$/, 'sentry'], [/^airdrop_(marker_mp|sentry_marker_mp)$/, 'airdrop'], [/^nuke_mp$/, 'nuke'], [/^emp_mp$/, 'emp'],
]
export const streakOf = (weapon: string) => streakWeapons.find(([pattern]) => pattern.test(weapon.toLowerCase()))?.[1]

export interface StreakLine { streak: string; name: string; used: number | null; kills: number }
export function killstreakLines(v: Pick<PlayerStats, 'weapons' | 'killstreaks'>): StreakLine[] {
  const lines = new Map<string, StreakLine>()
  const line = (id: string) => { const streak = sameStreak[id] || id; if (!lines.has(streak)) lines.set(streak, { streak, name: streaks[streak] || streak.replaceAll('_', ' '), used: v.killstreaks.length ? 0 : null, kills: 0 }); return lines.get(streak)! }
  // Only the placed gun counts, or one sentry would be called in twice.
  for (const s of v.killstreaks) if (!sameStreak[s.streak]) line(s.streak).used! += s.used
  for (const w of v.weapons) { const id = streakOf(w.weapon); if (id && w.kills) line(id).kills += w.kills }
  return [...lines.values()].sort((a, b) => b.kills - a.kills || (b.used || 0) - (a.used || 0) || a.name.localeCompare(b.name))
}

/** Weapons the player used, without killstreaks and those that only hit them. */
export const usedWeapons = (list: WeaponStat[]) => list.filter(w => !streakOf(w.weapon) && w.kills + w.hits + (w.shots || 0) > 0)

export interface WeaponGroup { base: string; name: string; kind: string; kills: number; headshots: number | null; hits: number; damage: number; accuracy: number | null; share: number; attachment?: string }
/** One line for each weapon, whatever was attached to it. */
export function weaponGroups(list: WeaponStat[]): WeaponGroup[] {
  const used = usedWeapons(list), total = Math.max(1, used.reduce((n, w) => n + w.kills, 0))
  const groups = new Map<string, WeaponStat[]>()
  for (const w of used) { const { base } = describeWeapon(w.weapon); groups.set(base, [...(groups.get(base) || []), w]) }
  return [...groups].map(([base, all]) => {
    const sum = (pick: (w: WeaponStat) => number) => all.reduce((n, w) => n + pick(w), 0), kills = sum(w => w.kills), shots = sum(w => w.shots || 0)
    const best = [...all].sort((a, b) => b.kills - a.kills)[0]!
    return { base, name: describeWeapon(best.weapon).name, kind: weaponClass(base), kills, headshots: all.some(w => w.headshots === null) ? null : sum(w => w.headshots!), hits: sum(w => w.hits), damage: sum(w => w.damage), accuracy: shots ? sum(w => (w.accuracy || 0) * (w.shots || 0)) / shots : null, share: kills / total * 100, attachment: describeWeapon(best.weapon).attachments.join(' · ') || undefined }
  }).sort((a, b) => b.kills - a.kills || b.hits - a.hits)
}

/** The first three places, only where being first is an honour. */
export const podium = (v: LeaderboardPage, b: Board): LeaderboardRow[] | undefined =>
  b.ascending || b.search || b.page > 1 || b.sort === 'deaths' || b.sort === 'losses' || !v.items.length ? undefined
    : v.items.slice(0, 3).filter(r => r.qualified && (b.sort === 'streak' ? r.best_streak : r[b.sort] || 0) > 0)

/** Share of finished matches won, leaving draws out. */
export const winRate = (v: Pick<StatTotals, 'wins' | 'losses'>) => v.wins === null || v.losses === null || !(v.wins + v.losses) ? null : v.wins / (v.wins + v.losses) * 100

export function favourites(list: WeaponStat[]) {
  const best = (counts: Map<string, number>) => [...counts].sort((a, b) => b[1] - a[1])[0]
  const guns = new Map<string, number>(), extras = new Map<string, number>()
  for (const w of usedWeapons(list)) {
    if (!w.kills) continue
    const v = describeWeapon(w.weapon)
    guns.set(v.name, (guns.get(v.name) || 0) + w.kills)
    for (const a of v.attachments) extras.set(a, (extras.get(a) || 0) + w.kills)
  }
  const pair = (v?: [string, number]) => v && { name: v[0], kills: v[1] }
  return { weapon: pair(best(guns)), attachment: pair(best(extras)), used: new Set(usedWeapons(list).map(w => describeWeapon(w.weapon).base)).size }
}

/** The parts of a body, as the game names them, from top to bottom. */
export const bodyParts: Record<string, string> = {
  helmet: 'Helmet', head: 'Head', neck: 'Neck', torso_upper: 'Chest', torso_lower: 'Stomach',
  right_arm_upper: 'Right upper arm', left_arm_upper: 'Left upper arm', right_arm_lower: 'Right forearm', left_arm_lower: 'Left forearm', right_hand: 'Right hand', left_hand: 'Left hand',
  right_leg_upper: 'Right thigh', left_leg_upper: 'Left thigh', right_leg_lower: 'Right lower leg', left_leg_lower: 'Left lower leg', right_foot: 'Right foot', left_foot: 'Left foot', gun: 'Weapon', shield: 'Shield',
}

/** Chart points for matches, oldest first, on a 1000 by 200 drawing. */
export function matchPoints(list: MatchStat[]) {
  const values = list.map(m => m.kills / Math.max(m.deaths, 1)), highest = Math.max(1, ...values), top = highest <= 2 ? 2 : Math.ceil(highest)
  return { top, points: list.map((match, i) => ({ match, kd: values[i]!, x: list.length > 1 ? 14 + i / (list.length - 1) * 972 : 500, y: 188 - values[i]! / top * 176 })) }
}

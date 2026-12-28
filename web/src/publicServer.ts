import type { MatchRoster } from './MatchRoster.vue'
import type { PopulationSample } from './population'

export interface PublicServer { id: string; name: string; game: string; status: string; checked_at: number; map?: string; game_type?: string; clients?: number; capacity?: number; join_url?: string; banner_url?: string; live?: boolean }
export interface CommunityEvent { id: string; kind: string; player_id: string; name: string; message?: string; observed_at: number }
/** leaderboard says whether the server publishes its players' statistics. */
export interface ServerDetails { server: PublicServer; leaderboard: boolean; history: PopulationSample[]; activity: CommunityEvent[]; chat_enabled: boolean; roster?: MatchRoster }

export type ServerPart = 'live' | 'activity' | 'leaderboard'
/** The parts of a server's page that a visitor can open. The first one opens by itself. */
export function serverParts(details: ServerDetails, plugin: boolean): ServerPart[] {
  // A plugin with a leaderboard of its own counts differently, so ours would contradict it.
  return [...(details.server.live ? ['live' as const] : []), 'activity', ...(details.leaderboard && !plugin ? ['leaderboard' as const] : [])]
}
/** The most players in the last day, or undefined when nobody counted. */
export function busiest(history: PopulationSample[]): PopulationSample | undefined {
  return history.reduce<PopulationSample | undefined>((best, v) => v.status === 'online' && v.clients !== null && v.clients > (best?.clients ?? 0) ? v : best, undefined)
}
/** The maps of the last day, newest first, with the time each was first seen. */
export function latestMaps(history: PopulationSample[], most: number): { map: string; at: number }[] {
  const maps: { map: string; at: number }[] = []
  for (const v of history) if (v.map && maps[maps.length - 1]?.map !== v.map) maps.push({ map: v.map, at: v.observed_at })
  return maps.reverse().slice(0, most)
}

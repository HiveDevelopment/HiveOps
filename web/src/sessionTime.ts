export function sessionDuration(seconds: number): string {
  const value = Math.max(0, Math.floor(Number.isFinite(seconds) ? seconds : 0))
  const hours = Math.floor(value / 3600), minutes = Math.floor(value % 3600 / 60), remainder = value % 60
  return hours ? `${hours}h ${minutes}m ${remainder}s` : minutes ? `${minutes}m ${remainder}s` : `${remainder}s`
}
export function sessionState(state: string): string {
  return ({ observed: 'In the game', unconfirmed: 'Unconfirmed', historical: 'Imported', closed: 'Ended' } as Record<string, string>)[state] || 'Unconfirmed'
}

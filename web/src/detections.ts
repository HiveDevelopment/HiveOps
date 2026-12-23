export const checks: { id: string; name: string; text: string }[] = [
  { id: 'offset', name: 'Aim offset', text: 'The view at the moment of a hit is not between the views just before and after it.' },
  { id: 'snap', name: 'Aim snapping', text: 'The aim jumps sharply just before hits.' },
  { id: 'strain', name: 'Fast aim changes', text: 'Large and quick aim changes over long distances, one after another.' },
  { id: 'recoil', name: 'No recoil', text: 'The weapon never moves the view on a whole map.' },
  { id: 'button', name: 'No attack button', text: 'Hits, although the attack button was never pressed on this map.' },
  { id: 'bone', name: 'Hits in one place', text: 'Too many hits land in the head or in one other place. Very good players can match this.' },
  { id: 'chest', name: 'Chest hits', text: 'Far more upper body than lower body hits. Very good players can match this.' },
]
export const checkName = (id: string) => checks.find(c => c.id === id)?.name || id

const states: Record<string, { label: string; tone: string }> = {
  recorded: { label: 'Recorded only', tone: '' },
  shadow: { label: 'Nothing done · shadow mode', tone: 'warning' },
  ranked: { label: 'Recorded only · has a rank', tone: '' },
  flagged: { label: 'Flagged', tone: 'success' },
  banned: { label: 'Banned', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
}
export const detectionState = (state: string) => states[state] || { label: state, tone: '' }

const places: Record<string, string> = { torso_upper: 'upper body', torso_lower: 'lower body' }
export const place = (location: string) => places[location] || location.replace(/^(left|right)_(\w+?)_(upper|lower)$/, '$3 $1 $2').replaceAll('_', ' ')

export const amount = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`

// measured says what a value means, because each check has its own unit.
export function measured(check: string, value: number, location: string): string {
  switch (check) {
    case 'bone': return `${Math.round(value * 100)}% ${place(location)}`
    case 'chest': return `${value.toFixed(1)} upper for each lower body hit`
    case 'snap': case 'offset': return `${value.toFixed(2)}° average`
    case 'strain': return value.toFixed(2)
    case 'button': return 'Never pressed on this map'
    default: return 'The view never moved'
  }
}

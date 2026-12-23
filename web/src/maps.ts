import catalog from '../maps/catalog.json'
const names = new Map(catalog.map(entry => [entry.id, entry.name]))
export function formatMap(id?: string | null): string { return id ? names.get(id) || id : 'Map unavailable' }

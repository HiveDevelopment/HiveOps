// Dates from a date field, in the viewer's own time zone.
export const dayStart = (day: string) => day ? new Date(`${day}T00:00:00`).getTime() || 0 : 0
export const dayEnd = (day: string) => { if (!day) return 0; const at = new Date(`${day}T00:00:00`); at.setDate(at.getDate() + 1); return at.getTime() - 1 || 0 }

export const actionGroups: [string, string][] = [['auth.login', 'Sign-ins'], ['auth.password', 'Password changes'], ['auth.two_factor', 'Two-factor login'], ['auth.api_key', 'API keys'], ['staff.', 'Staff accounts'], ['server.', 'Servers'], ['rcon.', 'RCON'], ['moderation.', 'Penalties'], ['ranks.', 'In-game ranks'], ['player', 'Player notes and tags'], ['tag.', 'Tag list'], ['protection.', 'Protection'], ['chat.', 'Chat commands'], ['messages.', 'Message settings'], ['announcement.', 'Announcements'], ['discord.', 'Discord'], ['site.', 'Website settings'], ['host.', 'Settings file and restarts']]

// Only real differences from the defaults are kept.
export function withRole(roles: Record<string, Record<string, boolean>>, role: string, permission: string, on: boolean, byDefault: boolean) {
  const result = Object.fromEntries(Object.entries(roles).map(([k, v]) => [k, { ...v }]))
  const own = result[role] ||= {}
  if (on === byDefault) delete own[permission]; else own[permission] = on
  if (!Object.keys(own).length) delete result[role]
  return result
}

export const listLines = (text: string) => text.split(/[\n,]/).map(v => v.trim()).filter(Boolean)

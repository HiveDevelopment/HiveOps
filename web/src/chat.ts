import type { ChatCommandRecord, CommandInfo, ChatHelp } from './api'

export const rankNames: Record<number, string> = { 0: 'User', 2: 'Trusted', 3: 'Moderator', 4: 'Administrator', 5: 'Senior Admin', 6: 'Owner' }
export const rankOptions = Object.entries(rankNames).map(([value, name]) => ({ value: Number(value), name }))

const states: Record<string, { label: string; tone: string }> = {
  running: { label: 'Working…', tone: '' },
  done: { label: 'Done', tone: 'success' },
  refused: { label: 'Refused', tone: '' },
  failed: { label: 'Failed', tone: 'danger' },
  uncertain: { label: 'Outcome unknown', tone: 'warning' },
  shadow: { label: 'Not run · shadow mode', tone: 'warning' },
  blocked: { label: 'Not run', tone: 'warning' },
}
export const commandState = (state: ChatCommandRecord['state']) => states[state] || { label: state, tone: '' }

export function usage(help: Pick<ChatHelp, 'prefix'>, command: Pick<CommandInfo, 'name' | 'syntax'>): string {
  return `${help.prefix}${command.name}${command.syntax ? ` ${command.syntax}` : ''}`
}

// Only changed commands are sent, so later defaults still reach the rest.
export function changedCommands(commands: CommandInfo[], original: CommandInfo[]) {
  const result: Record<string, { name: string; alias: string; rank: number; disabled: boolean }> = {}
  for (const v of commands) {
    const before = original.find(o => o.id === v.id)
    if (!before) continue
    const edited = v.name !== before.name || v.alias !== before.alias || v.rank !== before.rank || v.disabled !== before.disabled
    if (edited) result[v.id] = { name: v.name.trim(), alias: v.alias.trim(), rank: v.rank, disabled: v.disabled }
  }
  return result
}

export const ruleLines = (text: string) => text.split('\n').map(v => v.trim()).filter(Boolean)

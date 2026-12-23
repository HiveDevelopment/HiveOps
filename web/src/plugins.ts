import type { PluginField, PluginState } from './api'

export function emptyRow(fields: PluginField[]): Record<string, unknown> {
  return Object.fromEntries(fields.map(v => [v.key, structuredClone(v.default)]))
}

export function pluginStatus(v: Pick<PluginState, 'running' | 'problem' | 'servers'>): { label: string; tone: string } {
  if (v.problem) return { label: 'Stopped', tone: 'danger' }
  if (v.running) return { label: 'On', tone: 'success' }
  return v.servers.length ? { label: 'Starting', tone: 'warning' } : { label: 'Off', tone: '' }
}

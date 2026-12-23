import { expect, it } from 'vitest'
import { emptyRow, pluginStatus } from './plugins'
import type { PluginField } from './api'

it('fills a new row with its defaults without sharing them', () => {
  const fields: PluginField[] = [{ key: 'name', label: '', help: '', kind: 'text', default: '', min: 1, max: 5 }, { key: 'rank', label: '', help: '', kind: 'choice', default: '0', min: 0, max: 0 }, { key: 'rows', label: '', help: '', kind: 'list', default: [], min: 0, max: 3 }]
  const row = emptyRow(fields)
  expect(row).toEqual({ name: '', rank: '0', rows: [] })
  expect(row.rows).not.toBe(fields[2].default)
})
it('shows a problem before anything else', () => {
  expect(pluginStatus({ running: false, problem: 'x', servers: ['a'] }).label).toBe('Stopped')
  expect(pluginStatus({ running: true, problem: '', servers: ['a'] }).label).toBe('On')
  expect(pluginStatus({ running: false, problem: '', servers: [] }).label).toBe('Off')
})

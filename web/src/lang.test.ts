import { readdirSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { translate } from './lang'
import { locales } from './locales'
import { bodyParts, weaponClasses } from './stats'

const source = readdirSync('src').filter(f => /\.(vue|ts)$/.test(f) && !/test|locales/.test(f)).map(f => readFileSync(`src/${f}`, 'utf8')).join('\n')
describe('website languages', () => {
  it('translates every text the pages ask for, in every language', () => {
    const used = [...source.matchAll(/(?<![\w.])t\('((?:[^'\\]|\\.)*)'/g)].map(m => m[1]!.replace(/\\'/g, "'"))
    used.push(...[...source.matchAll(/ label: '([^']+)'(?:, icon|, entries)/g)].map(m => m[1]!))
    used.push(...Object.values(bodyParts), ...weaponClasses)
    expect(used.length).toBeGreaterThan(60)
    for (const [code, texts] of Object.entries(locales)) for (const text of used) expect(texts[text], `${code}: ${text}`).toBeTruthy()
  })
  it('fills in values and falls back to English', () => {
    expect(translate('de', 'Page {0} of {1} · {2} in total', [2, 3, 9])).toBe('Seite 2 von 3 · 9 insgesamt')
    expect(translate('de', 'Not translated {0}', ['x'])).toBe('Not translated x')
    expect(translate('xx', 'Servers')).toBe('Servers')
  })
})

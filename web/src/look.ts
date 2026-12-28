import { computed, reactive } from 'vue'
import { addressChanged } from './address'
import { api } from './api'
import { chooseLanguage } from './lang'

export interface Look { name: string; title: string; tagline: string; preset: string; accent: string; mode: string; lock_theme: boolean; festive: string; language: string; about: boolean; pictures: boolean; logo: string; icon: string }
export const look = reactive<Look>({ name: '', title: '', tagline: '', preset: 'hive', accent: '', mode: 'dark', lock_theme: false, festive: '', language: 'en', about: false, pictures: false, logo: '', icon: '' })
const own = reactive({ theme: '' })
export const siteName = computed(() => look.name || 'HiveOps')
export const siteTitle = computed(() => look.title || siteName.value)
export const theme = computed(() => (!look.lock_theme && own.theme) || (look.mode === 'light' ? 'light' : 'dark'))

export type RGB = [number, number, number]
export const rgb = (hex: string): RGB => [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16)) as RGB
const hex = (c: RGB) => '#' + c.map(v => Math.round(v).toString(16).padStart(2, '0')).join('')
function light(c: RGB) { const [r, g, b] = c.map(v => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4 }) as RGB; return 0.2126 * r + 0.7152 * g + 0.0722 * b }
export function contrast(a: string, b: string) { const [x, y] = [light(rgb(a)), light(rgb(b))].sort((p, q) => q - p) as [number, number]; return (x + 0.05) / (y + 0.05) }

/** The chosen colour, moved towards white or black until text in it is readable. */
export function readable(accent: string, mode: string): { accent: string; text: string } {
  const back = mode === 'light' ? '#f4f4f5' : '#15181b', goal = mode === 'light' ? 0 : 255
  let result = accent
  for (let step = 0; step <= 20 && contrast(result, back) < 4.6; step++) result = hex(rgb(accent).map(v => v + (goal - v) * step / 20) as RGB)
  return { accent: result, text: contrast(result, '#ffffff') >= contrast(result, '#111111') ? '#ffffff' : '#111111' }
}

export function applyLook() {
  const root = document.documentElement
  root.dataset.theme = theme.value; root.dataset.preset = look.preset
  const colour = /^#[0-9a-f]{6}$/.test(look.accent) ? readable(look.accent, theme.value) : undefined
  for (const [name, value] of [['--accent', colour?.accent], ['--accent-strong', colour?.accent], ['--accent-text', colour?.text]] as const) if (value) root.style.setProperty(name, value); else root.style.removeProperty(name)
  document.querySelectorAll<HTMLLinkElement>('link[rel=icon], link[rel=apple-touch-icon]').forEach(link => { link.href = look.icon || '/branding/hive-icon.png' })
}
// The server names the page that was opened first, often better than is known here, such
// as a match. After that the website does it.
let moved = false
export function pageTitle(page: string, always = false) { if (moved || always) document.title = page ? `${page} · ${siteTitle.value}` : siteTitle.value }
export function toggleTheme() { own.theme = theme.value === 'dark' ? 'light' : 'dark'; localStorage.setItem('hiveops-theme', own.theme); applyLook() }
export async function loadLook() {
  window.addEventListener(addressChanged, () => { moved = true }, { once: true })
  const saved = localStorage.getItem('hiveops-theme'); own.theme = saved === 'dark' || saved === 'light' ? saved : ''
  applyLook()
  try { Object.assign(look, await api<Look>('/site')) } catch { /* The standard look still works. */ }
  chooseLanguage(look.language); applyLook()
}

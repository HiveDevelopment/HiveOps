import { computed, ref } from 'vue'
import { locales } from './locales'

export const languages: Record<string, string> = { en: 'English', de: 'Deutsch', es: 'Español', fr: 'Français' }
const known = (v: string | null | undefined): v is string => !!v && v in languages
const own = ref(''), site = ref('en')
export const language = computed(() => own.value || site.value)
function apply() { if (typeof document !== 'undefined') document.documentElement.lang = language.value }
export function chooseLanguage(fromSite: string) {
  site.value = known(fromSite) ? fromSite : 'en'
  const saved = localStorage.getItem('hiveops-language'); own.value = known(saved) ? saved : ''
  apply()
}
export function setLanguage(code: string) { if (!known(code)) return; own.value = code; localStorage.setItem('hiveops-language', code); apply() }
export function translate(code: string, english: string, values: (string | number)[] = []) {
  return (locales[code]?.[english] ?? english).replace(/\{(\d)\}/g, (_, i: string) => String(values[Number(i)] ?? ''))
}
/** Translates by the English text, which is also what shows when a text is missing. */
export const t = (english: string, ...values: (string | number)[]) => translate(language.value, english, values)

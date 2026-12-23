import { computed, ref } from 'vue'

// The festive looks an owner can choose. The list of them and their dates are in
// internal/site/festive.go. A new one needs an entry there and one here.
// Everything is drawn from the shapes below; no pictures are loaded.

/** One filled or outlined path. Colours that differ in the light theme are variables in style.css. */
export interface Part { d: string; fill?: string; line?: string; width?: number }
/** Pieces that move over the page. Colours are for the dark and the light theme. */
export interface Drift {
  shape: string; dark: string[]; light: string[]
  count: number // on a wide screen; a phone gets about a third
  size: [number, number] // half the width, in pixels
  move: 'fall' | 'rise' | 'fly'
  speed: number // pixels each second
  spin?: boolean
}
export interface Season { name: string; glow: string; edge: Part[]; hanging: { x: number; parts: Part[] }[]; scene: Part[]; drift: Drift[] }

const oval = (x: number, y: number, rx: number, ry = rx) => `M${x - rx} ${y}a${rx} ${ry} 0 1 0 ${2 * rx} 0a${rx} ${ry} 0 1 0 ${-2 * rx} 0Z`
const place = (parts: Part[], x: number, y: number, size = 1): Part[] => parts.map(p => ({ ...p, width: p.width && p.width * size, d: scaled(p.d, x, y, size) }))
/** Moves and scales a path whose capital letters are absolute and small ones relative. */
export function scaled(d: string, x: number, y: number, size: number) {
  return (d.match(/[a-zA-Z][^a-zA-Z]*/g) || []).map(step => {
    const letter = step[0]!, n = (step.slice(1).match(/-?\d*\.?\d+/g) || []).map(Number), r = (v: number) => Math.round(v * 100) / 100
    if (letter === 'a') return letter + n.map((v, i) => i % 7 === 2 || i % 7 === 3 || i % 7 === 4 ? v : r(v * size)).join(' ')
    if (letter === 'H') return letter + n.map(v => r(v * size + x)).join(' ')
    if (letter === 'V') return letter + n.map(v => r(v * size + y)).join(' ')
    return letter + n.map((v, i) => r(v * size + (letter === letter.toLowerCase() ? 0 : i % 2 ? y : x))).join(' ')
  }).join('')
}

// Shapes are about 12 units wide or high around 0 0.
const heart = 'M0 6C-8 0-7-6-3-6C-1.4-6-.4-5 0-3.8C.4-5 1.4-6 3-6C7-6 8 0 0 6Z'
const star = 'M0-6L1.8-2L6-1.7L2.8 1L3.8 5.2L0 3L-3.8 5.2L-2.8 1L-6-1.7L-1.8-2Z'
const bat = 'M0-1.5L-1-3.2L-1.5-1.6C-3-2.6-4-4.6-7-4.4C-6-3-6.6-.8-6.6 1C-5.4 .2-4.2 .6-3.6 2.2C-2.6 1.4-1 2 0 4.4C1 2 2.6 1.4 3.6 2.2C4.2 .6 5.4 .2 6.6 1C6.6-.8 6-3 7-4.4C4-4.6 3-2.6 1.5-1.6L1-3.2Z'
const petal = 'M0-6C4-3 4 3 0 6C-3-1-3-3 0-6Z'
const leaf = 'M0 6L-.4 3C-5 3-5 0-3.4-.6C-5-2-3-3.4-2-2.6C-2-4.6-.6-5 0-6C.6-5 2-4.6 2-2.6C3-3.4 5-2 3.4-.6C5 0 5 3 .4 3Z'
export const shapes: Record<string, string> = { flake: oval(0, 0, 6), heart, star, bat, petal, leaf, paper: 'M-3-6H3V6H-3Z' }

const snow = 'var(--festive-snow)', wire: Part = { d: 'M0 3Q60 21 120 3Q180 21 240 3', line: 'var(--festive-wire)', width: 1.5 }
/** Height of the wire above, so that things hang from it. */
const wireAt = (x: number) => { const t = (x % 120) / 120; return 3 + 36 * t * (1 - t) }
const hang = (parts: Part[], x: number, drop: number, size = 1) => ({ x, parts: [{ d: `M${x} ${wireAt(x)}V${wireAt(x) + drop}`, line: 'var(--festive-wire)', width: 1 }, ...place(parts, x, wireAt(x) + drop, size)] })
const bulb = (colour: string): Part[] => [{ d: oval(0, 5, 7, 8), fill: `color-mix(in srgb, ${colour} 22%, transparent)` }, { d: 'M-1.8-1H1.8V2H-1.8Z', fill: '#7d8590' }, { d: oval(0, 5.6, 3.2, 4.4), fill: colour }]
const pumpkin: Part[] = [
  { d: 'M-1-5C-1-7 0-8 2-8L2.4-6.6C1.2-6.6 1-6 1-5Z', fill: '#4f8a3c' },
  { d: oval(-3.6, 0, 3.6, 5), fill: '#d9660f' }, { d: oval(3.6, 0, 3.6, 5), fill: '#d9660f' }, { d: oval(0, 0, 3.6, 5.4), fill: '#f0801f' },
  { d: 'M-3.6-1L-2.2-3L-.9-1ZM.9-1L2.2-3L3.6-1ZM-4 1.2L-2 2L-1 1.4L0 2.2L1 1.4L2 2L4 1.2C3 4.4-3 4.4-4 1.2Z', fill: '#3a1a05' },
]
const blossom = (colour: string): Part[] => [...[0, 1, 2, 3, 4].map(i => ({ d: oval(Math.round(Math.sin(i * 1.2566) * 32) / 10, Math.round(-Math.cos(i * 1.2566) * 32) / 10, 2.5), fill: colour })), { d: oval(0, 0, 1.8), fill: '#f6c944' }]
const pine: Part[] = [{ d: 'M-2 0H2V-6H-2Z', fill: '#7a5230' }, { d: 'M-13-5L0-22L13-5ZM-10-15L0-30L10-15ZM-7-25L0-38L7-25Z', fill: '#2f7d4f' }]
const bow = (colour: string): Part => ({ d: 'M0 0C-6-6-8 0 0 0C8 0 6-6 0 0Z', line: colour, width: 1.6 })
const gift = (box: string, band: string): Part[] => [{ d: 'M-7-11H7V0H-7Z', fill: box }, { d: 'M-1.4-11H1.4V0H-1.4Z', fill: band }, ...place([bow(band)], 0, -11)]
const burst = (colour: string): Part => ({ d: Array.from({ length: 12 }, (_, i) => { const a = i * Math.PI / 6, f = (r: number) => `${(Math.cos(a) * r).toFixed(1)} ${(Math.sin(a) * r).toFixed(1)}`; return `M${f(i % 2 ? 5 : 4)}L${f(i % 2 ? 9 : 14)}` }).join(''), line: colour, width: 1.8 })
const tulip = (colour: string): Part[] => [{ d: 'M0 0V-14', line: '#3f8f54', width: 1.8 }, { d: 'M0 0C-7-3-7-8-6-11C-3-8 0-5 0 0Z', fill: '#4fa566' }, { d: 'M-5-24L-2.4-20L0-25L2.4-20L5-24C6.5-16 4-13 0-13C-4-13-6.5-16-5-24Z', fill: colour }]

// A garland is 240 wide and repeats. A scene is 120 by 44 and stands on its lower edge.
export const seasons: Record<string, Season> = {
  winter: {
    name: 'Winter, with snow', glow: '#8ec5ff',
    edge: [{ d: 'M0 0H240V8C228 8 226 18 216 18C206 18 204 9 192 9C182 9 182 26 172 26C162 26 162 11 150 11C140 11 138 16 128 16C118 16 118 8 106 8C96 8 96 22 86 22C76 22 76 10 64 10C54 10 54 17 44 17C34 17 34 8 22 8C12 8 8 8 0 8Z', fill: snow }],
    hanging: [],
    scene: [...place(pine, 22, 42, .95), { d: 'M16 13L22 6L28 13Q25 15 22 13Q19 15 16 13Z', fill: snow }, { d: 'M0 44C20 36 60 40 78 38C95 36 110 40 120 44Z', fill: snow }, { d: oval(84, 31, 10), fill: snow }, { d: oval(84, 16, 7), fill: snow },
      { d: 'M78 10H90V8H88V2H80V8H78Z', fill: '#39424e' }, { d: 'M77.5 20C82 23 86 23 90.5 20V22.5C86 25.5 82 25.5 77.5 22.5ZM87 23L89.5 31H86.5L85 24Z', fill: '#d6483f' }, { d: 'M84 16L93 17.6L84 18.4Z', fill: '#f0801f' }, { d: oval(81.6, 14, 1) + oval(86.4, 14, 1) + oval(84, 29, 1.1) + oval(84, 34, 1.1), fill: '#39424e' }],
    drift: [{ shape: 'flake', dark: ['#ffffff', '#dbeafe'], light: ['#8fb4dc', '#a9c3e0'], count: 110, size: [1.2, 3.6], move: 'fall', speed: 34 }],
  },
  christmas: {
    name: 'Christmas', glow: '#e0524a',
    edge: [wire], hanging: ['#ef5350', '#f6c944', '#43b36b', '#4d9df0', '#ef5350', '#43b36b'].map((colour, i) => hang(bulb(colour), 20 + i * 40, 1)),
    scene: [...place(pine, 60, 44, .95), ...place([{ d: star, fill: '#f6c944' }], 60, 7, .8), { d: oval(55, 36, 1.7) + oval(62, 20, 1.5), fill: '#ef5350' }, { d: oval(66, 35, 1.7) + oval(57, 26, 1.5), fill: '#f6c944' }, ...place(gift('#c9453d', '#f6e3b0'), 34, 44), ...place(gift('#3c7fc4', '#ffffff'), 88, 44, 1.2)],
    drift: [{ shape: 'flake', dark: ['#ffffff', '#dbeafe'], light: ['#8fb4dc', '#a9c3e0'], count: 50, size: [1.2, 3], move: 'fall', speed: 28 }],
  },
  newyear: {
    name: 'New Year', glow: '#e5b93c',
    edge: [wire], hanging: [20, 60, 100, 140, 180, 220].map((x, i) => hang([{ d: i % 2 ? oval(0, 3, 4) : star, fill: i % 2 ? 'var(--festive-silver)' : '#e5b93c' }], x, i % 2 ? 2 : 6, i % 2 ? 1 : .95)),
    scene: [...place([burst('#e5b93c')], 30, 20), ...place([burst('#d65db1')], 64, 14, .8), ...place([burst('#4d9df0')], 94, 24, .95), { d: 'M30 44Q31 38 30 36M64 44Q62 34 64 28M94 44Q96 41 94 39', line: 'var(--festive-wire)', width: 1.2 }],
    drift: [{ shape: 'paper', dark: ['#f1cf63', '#d9dee6', '#e58ac8', '#7fb8f5'], light: ['#c99a1c', '#8d97a5', '#c4509b', '#3c7fc4'], count: 30, size: [2, 3.6], move: 'fall', speed: 38, spin: true }],
  },
  valentines: {
    name: "Valentine's Day", glow: '#ee6a8f',
    edge: [wire], hanging: ['#e5486f', '#f7a3b8', '#e5486f', '#f7a3b8', '#e5486f', '#f7a3b8'].map((fill, i) => hang([{ d: heart, fill }], 20 + i * 40, 6, i % 2 ? .75 : 1)),
    scene: [...place([{ d: heart, fill: '#e5486f' }], 52, 27, 2.6), ...place([{ d: heart, fill: '#f7a3b8' }], 77, 33, 1.7), ...place([{ d: heart, fill: '#c22f56' }], 30, 36, 1.2)],
    drift: [{ shape: 'heart', dark: ['#f7a3b8', '#ee6a8f'], light: ['#e5809b', '#d9486f'], count: 20, size: [3, 6], move: 'rise', speed: 24 }],
  },
  spring: {
    name: 'Spring, with blossom', glow: '#8fcf7a',
    edge: [{ ...wire, line: '#5b9a5f', width: 2 }, ...[36, 84, 156, 204].flatMap(x => place([{ d: petal, fill: '#6fb873' }], x, wireAt(x) + 4, .8))],
    hanging: ['#f4b6cf', '#e88fb2', '#f4b6cf', '#e88fb2'].map((colour, i) => ({ x: 20 + i * 60, parts: place(blossom(colour), 20 + i * 60, wireAt(20 + i * 60) + 2, .95) })),
    scene: [...place(tulip('#e5638f'), 36, 44, 1.2), ...place(tulip('#f0b83c'), 58, 44, 1.45), ...place(tulip('#a57be0'), 80, 44, 1.15), { d: 'M20 44L23 37L26 44L30 39L33 44ZM90 44L93 38L96 44L100 36L103 44Z', fill: '#4fa566' }],
    drift: [{ shape: 'petal', dark: ['#f7c6d8', '#fbe3ec'], light: ['#e58fb0', '#eba9c2'], count: 22, size: [3, 5], move: 'fall', speed: 26, spin: true }],
  },
  halloween: {
    name: 'Halloween', glow: '#ff7a1a',
    edge: [wire], hanging: [hang(pumpkin, 20, 8, .95), hang([{ d: bat, fill: 'var(--festive-bat)' }], 60, 6, 1.35), hang([{ d: oval(0, 0, 3, 3.6) + oval(0, -3.6, 1.8), fill: 'var(--festive-bat)' }, { d: 'M-2-1L-6-4L-7 0M-2 1L-6 1L-7 5M2-1L6-4L7 0M2 1L6 1L7 5', line: 'var(--festive-bat)', width: 1 }], 100, 16, .8), hang(pumpkin, 140, 8, .95), hang([{ d: bat, fill: 'var(--festive-bat)' }], 180, 6, 1.35), hang([{ d: star, fill: '#f0b83c' }], 220, 7, .8)],
    scene: [{ d: 'M4 44V26C4 14 24 14 24 26V44Z', fill: 'var(--festive-stone)' }, { d: 'M10 26H18M10 30H18M14 22V34', line: 'var(--festive-wire)', width: 1.4 }, ...place(pumpkin, 50, 29, 2.7), ...place(pumpkin, 82, 34, 1.8), ...place([{ d: bat, fill: 'var(--festive-bat)' }], 102, 12, 1.5)],
    drift: [
      { shape: 'bat', dark: ['#8f74cf', '#7a5fbf'], light: ['#5a4591', '#6d57a8'], count: 7, size: [8, 14], move: 'fly', speed: 46 },
      { shape: 'leaf', dark: ['#e07b28', '#c9582a'], light: ['#d9731f', '#b94f22'], count: 16, size: [4, 7], move: 'fall', speed: 30, spin: true },
    ],
  },
}
export const seasonOf = (id: string): Season | undefined => Object.hasOwn(seasons, id) ? seasons[id] : undefined

/** Whether pieces may move over the page: the visitor's own choice, and that of their device. */
const browser = typeof window !== 'undefined'
const calm = browser ? window.matchMedia('(prefers-reduced-motion: reduce)') : undefined
export const lessMotion = ref(!!calm?.matches), stopped = ref(false)
calm?.addEventListener('change', e => { lessMotion.value = e.matches })
try { stopped.value = browser && localStorage.getItem('hiveops-festive') === 'still' } catch { /* Then it is not remembered. */ }
export const moving = computed(() => !lessMotion.value && !stopped.value)
export function toggleMotion() { stopped.value = !stopped.value; try { localStorage.setItem('hiveops-festive', stopped.value ? 'still' : 'moving') } catch { /* Lasts until the page is closed. */ } }

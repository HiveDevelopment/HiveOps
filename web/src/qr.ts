// A small QR code writer for the two-factor setup page: byte mode, error level L,
// versions 1 to 20. The secret never leaves the page to be drawn elsewhere.
const eccLength = [7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28]
const blockCount = [1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8]

function multiply(a: number, b: number): number {
  let result = 0
  for (let i = 7; i >= 0; i--) {
    result = (result << 1) ^ ((result >>> 7) * 0x11d)
    result ^= ((b >>> i) & 1) * a
  }
  return result
}

export function errorCorrection(data: number[], length: number): number[] {
  const divisor = Array<number>(length).fill(0)
  divisor[length - 1] = 1
  for (let i = 0, root = 1; i < length; i++, root = multiply(root, 2)) {
    for (let j = 0; j < length; j++) divisor[j] = multiply(divisor[j]!, root) ^ (divisor[j + 1] ?? 0)
  }
  const result = Array<number>(length).fill(0)
  for (const value of data) {
    const factor = value ^ result.shift()!
    result.push(0)
    divisor.forEach((d, i) => { result[i]! ^= multiply(d, factor) })
  }
  return result
}

function capacity(version: number): number {
  let bits = (16 * version + 128) * version + 64
  if (version >= 2) {
    const align = Math.floor(version / 7) + 2
    bits -= (25 * align - 10) * align - 55
    if (version >= 7) bits -= 36
  }
  return Math.floor(bits / 8)
}

export function formatBits(mask: number): number {
  const data = (1 << 3) | mask
  let rest = data
  for (let i = 0; i < 10; i++) rest = (rest << 1) ^ ((rest >>> 9) * 0x537)
  return ((data << 10) | rest) ^ 0x5412
}

export function versionBits(version: number): number {
  let rest = version
  for (let i = 0; i < 12; i++) rest = (rest << 1) ^ ((rest >>> 11) * 0x1f25)
  return (version << 12) | rest
}

export const maskAt = (mask: number, x: number, y: number): boolean => [
  (x + y) % 2, y % 2, x % 3, (x + y) % 3, (Math.floor(x / 3) + Math.floor(y / 2)) % 2,
  ((x * y) % 2) + ((x * y) % 3), (((x * y) % 2) + ((x * y) % 3)) % 2, (((x + y) % 2) + ((x * y) % 3)) % 2,
][mask] === 0

function alignment(version: number): number[] {
  if (version === 1) return []
  const count = Math.floor(version / 7) + 2, size = version * 4 + 17
  const step = Math.floor((version * 8 + count * 3 + 5) / (count * 4 - 4)) * 2
  const result = [6]
  for (let position = size - 7; result.length < count; position -= step) result.splice(1, 0, position)
  return result
}

function penalty(m: boolean[][]): number {
  const size = m.length
  let score = 0, dark = 0
  const lines = [...m, ...m.map((_, x) => m.map(row => row[x]!))]
  for (const line of lines) {
    let run = 1
    for (let i = 1; i <= size; i++) {
      if (i < size && line[i] === line[i - 1]) { run++; continue }
      if (run >= 5) score += run - 2
      run = 1
    }
    const text = '0000' + line.map(v => v ? '1' : '0').join('') + '0000'
    for (let i = 0; i + 11 <= text.length; i++) { const part = text.slice(i, i + 11); if (part === '10111010000' || part === '00001011101') score += 40 }
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    if (m[y]![x]) dark++
    if (x && y && m[y]![x] === m[y - 1]![x] && m[y]![x] === m[y]![x - 1] && m[y]![x] === m[y - 1]![x - 1]) score += 3
  }
  return score + Math.floor(Math.abs(dark * 20 - size * size * 10) / (size * size)) * 10
}

export function qrMatrix(text: string): boolean[][] {
  const bytes = [...new TextEncoder().encode(text)]
  let version = 1, dataLength = 0
  for (; ; version++) {
    if (version > 20) throw new Error('That text is too long for a QR code.')
    dataLength = capacity(version) - eccLength[version - 1]! * blockCount[version - 1]!
    if (4 + (version < 10 ? 8 : 16) + bytes.length * 8 <= dataLength * 8) break
  }
  const bits: number[] = []
  const append = (value: number, length: number) => { for (let i = length - 1; i >= 0; i--) bits.push((value >>> i) & 1) }
  append(4, 4); append(bytes.length, version < 10 ? 8 : 16); bytes.forEach(b => append(b, 8))
  append(0, Math.min(4, dataLength * 8 - bits.length)); append(0, (8 - bits.length % 8) % 8)
  const data: number[] = []
  for (let i = 0; i < bits.length; i += 8) data.push(bits.slice(i, i + 8).reduce((v, b) => v * 2 + b, 0))
  for (let pad = 0xec; data.length < dataLength; pad ^= 0xec ^ 0x11) data.push(pad)

  // Split into blocks, then take one codeword of each block in turn.
  const count = blockCount[version - 1]!, ecc = eccLength[version - 1]!, total = capacity(version)
  const short = count - total % count, shortLength = Math.floor(total / count) - ecc
  const blocks: number[][] = [], checks: number[][] = []
  for (let i = 0, at = 0; i < count; i++) {
    const length = shortLength + (i < short ? 0 : 1)
    blocks.push(data.slice(at, at + length)); checks.push(errorCorrection(blocks[i]!, ecc)); at += length
  }
  const words: number[] = []
  for (let i = 0; i <= shortLength; i++) for (const b of blocks) if (i < b.length) words.push(b[i]!)
  for (let i = 0; i < ecc; i++) for (const c of checks) words.push(c[i]!)

  const size = version * 4 + 17
  const m = Array.from({ length: size }, () => Array<boolean>(size).fill(false)), fixed = m.map(row => row.slice())
  const set = (x: number, y: number, dark: boolean) => { if (x >= 0 && y >= 0 && x < size && y < size) { m[y]![x] = dark; fixed[y]![x] = true } }
  for (let i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0) }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]] as const) for (let dy = -4; dy <= 4; dy++) for (let dx = -4; dx <= 4; dx++) { const d = Math.max(Math.abs(dx), Math.abs(dy)); set(cx + dx, cy + dy, d !== 2 && d !== 4) }
  const spots = alignment(version), last = spots.length - 1
  spots.forEach((cy, i) => spots.forEach((cx, j) => {
    if ((i === 0 && j === 0) || (i === 0 && j === last) || (i === last && j === 0)) return
    for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1)
  }))
  const format = (mask: number) => {
    const value = formatBits(mask), bit = (i: number) => ((value >>> i) & 1) === 1
    for (let i = 0; i <= 5; i++) set(8, i, bit(i))
    set(8, 7, bit(6)); set(8, 8, bit(7)); set(7, 8, bit(8))
    for (let i = 9; i < 15; i++) set(14 - i, 8, bit(i))
    for (let i = 0; i < 8; i++) set(size - 1 - i, 8, bit(i))
    for (let i = 8; i < 15; i++) set(8, size - 15 + i, bit(i))
    set(8, size - 8, true)
  }
  format(0)
  if (version >= 7) for (let i = 0, value = versionBits(version); i < 18; i++) { const a = size - 11 + i % 3, b = Math.floor(i / 3), dark = ((value >>> i) & 1) === 1; set(a, b, dark); set(b, a, dark) }
  let at = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let step = 0; step < size; step++) for (let j = 0; j < 2; j++) {
      const x = right - j, y = ((right + 1) & 2) === 0 ? size - 1 - step : step
      if (!fixed[y]![x] && at < words.length * 8) { m[y]![x] = ((words[at >>> 3]! >>> (7 - (at & 7))) & 1) === 1; at++ }
    }
  }
  const flip = (mask: number) => { for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!fixed[y]![x] && maskAt(mask, x, y)) m[y]![x] = !m[y]![x] }
  let best = 0, lowest = Infinity
  for (let mask = 0; mask < 8; mask++) { flip(mask); format(mask); const score = penalty(m); if (score < lowest) { lowest = score; best = mask } flip(mask) }
  flip(best); format(best)
  return m
}

/** The dark squares as one SVG path, inside a quiet zone of four squares. */
export function qrPath(text: string): { size: number; path: string } {
  const m = qrMatrix(text)
  return { size: m.length + 8, path: m.flatMap((row, y) => row.flatMap((dark, x) => dark ? [`M${x + 4} ${y + 4}h1v1h-1z`] : [])).join('') }
}

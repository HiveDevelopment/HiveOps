import { describe, expect, it } from 'vitest'
import { errorCorrection, formatBits, maskAt, qrMatrix, qrPath, versionBits } from './qr'

// Reads a code the way a scanner does after locating it, without help from the writer.
function read(m: boolean[][]): string {
  const size = m.length, version = (size - 17) / 4
  let format = 0
  const spots: [number, number][] = [[8, 0], [8, 1], [8, 2], [8, 3], [8, 4], [8, 5], [8, 7], [8, 8], [7, 8], [5, 8], [4, 8], [3, 8], [2, 8], [1, 8], [0, 8]]
  spots.forEach(([x, y], i) => { if (m[y]![x]) format |= 1 << i })
  const mask = ((format ^ 0x5412) >>> 10) & 7
  expect((format ^ 0x5412) >>> 13).toBe(1)
  // Only versions with one alignment pattern and one block are read here.
  const c = size - 7
  const reserved = (x: number, y: number) => x === 6 || y === 6 || (x < 9 && y < 9) || (x >= size - 8 && y < 9) || (x < 9 && y >= size - 8) || (version > 1 && Math.abs(x - c) <= 2 && Math.abs(y - c) <= 2)
  const bits: number[] = []
  let up = true
  for (let x = size - 1; x > 0; x -= 2) {
    if (x === 6) x--
    for (let i = 0; i < size; i++) { const y = up ? size - 1 - i : i; for (const at of [x, x - 1]) if (!reserved(at, y)) bits.push(Number(m[y]![at]! !== maskAt(mask, at, y))) }
    up = !up
  }
  const word = (at: number, length: number) => bits.slice(at, at + length).reduce((v, b) => v * 2 + b, 0)
  expect(word(0, 4)).toBe(4)
  return new TextDecoder().decode(Uint8Array.from({ length: word(4, 8) }, (_, i) => word(12 + i * 8, 8)))
}

describe('QR codes', () => {
  it('matches the worked examples of the standard', () => {
    expect(errorCorrection([16, 32, 12, 86, 97, 128, 236, 17, 236, 17, 236, 17, 236, 17, 236, 17], 10)).toEqual([165, 36, 212, 193, 237, 54, 199, 135, 44, 85])
    expect(formatBits(0).toString(2)).toBe('111011111000100')
    expect(versionBits(7).toString(2).padStart(18, '0')).toBe('000111110010010100')
  })
  it('can be read back', () => {
    for (const text of ['A', 'otpauth://totp/x?secret=ABC', 'otpauth://totp/HiveOps:admin?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=HiveOps', 'Üben']) expect(read(qrMatrix(text))).toBe(text)
  })
  it('grows with the text and refuses what does not fit', () => {
    expect(qrMatrix('x'.repeat(250)).length).toBeGreaterThan(50)
    expect(qrPath('x').size).toBe(29)
    expect(() => qrMatrix('x'.repeat(1000))).toThrow()
  })
})

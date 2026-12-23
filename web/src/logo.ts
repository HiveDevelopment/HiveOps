import { api } from './api'

export type LogoKind = 'logo' | 'icon'
export const logoTypes = 'image/png,image/jpeg,image/webp,image/gif,image/svg+xml'
const box: Record<LogoKind, [number, number]> = { logo: [800, 280], icon: [256, 256] }
const maxFile = 10 << 20, maxUpload = 1 << 20

/** The largest size that fits. Pixels are never blown up, drawings are. */
export function fit(width: number, height: number, [maxWidth, maxHeight]: [number, number], enlarge = false): [number, number] {
  const scale = Math.min(maxWidth / width, maxHeight / height, enlarge ? Infinity : 1)
  return [Math.max(1, Math.round(width * scale)), Math.max(1, Math.round(height * scale))]
}
/** Width and height of a drawing, from its viewBox or else its own size. */
export function drawingSize(viewBox: string | null, width: string | null, height: string | null): [number, number] {
  const sides = (viewBox || '').trim().split(/[\s,]+/).map(Number)
  const size: [number, number] = sides.length === 4 && sides.every(Number.isFinite) ? [sides[2]!, sides[3]!] : [parseFloat(width || ''), parseFloat(height || '')]
  return size[0] > 0 && size[1] > 0 ? size : [300, 150]
}

const read = (file: File, how: 'readAsDataURL' | 'readAsText') => new Promise<string>((done, failed) => { const r = new FileReader(); r.onload = () => done(r.result as string); r.onerror = () => failed(new Error('This file cannot be read.')); r[how](file) })

async function open(file: File, kind: LogoKind): Promise<{ picture: HTMLImageElement; size: [number, number] }> {
  const picture = new Image()
  let size: [number, number] | undefined
  if (file.type === 'image/svg+xml') {
    const root = new DOMParser().parseFromString(await read(file, 'readAsText'), 'image/svg+xml').documentElement
    if (root.nodeName !== 'svg') throw new Error('This SVG file is damaged.')
    const own = drawingSize(root.getAttribute('viewBox'), root.getAttribute('width'), root.getAttribute('height'))
    if (!root.getAttribute('viewBox')) root.setAttribute('viewBox', `0 0 ${own[0]} ${own[1]}`)
    size = fit(...own, box[kind], true)
    root.setAttribute('width', String(size[0])); root.setAttribute('height', String(size[1]))
    // A browser runs no scripts and loads nothing for a drawing shown as a picture.
    picture.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(new XMLSerializer().serializeToString(root))}`
  } else picture.src = await read(file, 'readAsDataURL')
  try { await picture.decode() } catch { throw new Error('This picture cannot be opened. Try a PNG file.') }
  return { picture, size: size || fit(picture.naturalWidth, picture.naturalHeight, box[kind]) }
}

/** Draws any picture this browser can open into a PNG. HiveOps only takes those, so no SVG is ever stored. */
export async function toPNG(file: File, kind: LogoKind): Promise<Blob> {
  if (file.size > maxFile) throw new Error('Choose a picture smaller than 10 MB.')
  const { picture, size } = await open(file, kind)
  for (let scale = 1; scale > 0.2; scale *= 0.75) {
    const width = Math.max(1, Math.round(size[0] * scale)), height = Math.max(1, Math.round(size[1] * scale))
    const canvas = document.createElement('canvas')
    // An icon is always square, with the picture in the middle.
    canvas.width = kind === 'icon' ? Math.max(width, height) : width; canvas.height = kind === 'icon' ? canvas.width : height
    const context = canvas.getContext('2d')!
    context.imageSmoothingQuality = 'high'
    context.drawImage(picture, Math.round((canvas.width - width) / 2), Math.round((canvas.height - height) / 2), width, height)
    const blob = await new Promise<Blob | null>(done => canvas.toBlob(done, 'image/png'))
    if (blob && blob.size <= maxUpload) return blob
  }
  throw new Error('This picture is too detailed. Try a simpler one.')
}
export const saveLogo = (kind: LogoKind, picture: Blob) => api<void>(`/site-settings/images/${kind}`, { method: 'PUT', body: picture, headers: { 'Content-Type': 'image/png' } })
export const removeLogo = (kind: LogoKind) => api<void>(`/site-settings/images/${kind}`, { method: 'DELETE' })

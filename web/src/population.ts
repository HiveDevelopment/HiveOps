export interface PopulationSample { observed_at: number; status: string; clients: number | null; capacity: number | null; map?: string }

export function nearestPopulationSample(samples: PopulationSample[], start: number, end: number, fraction: number): PopulationSample | undefined {
  const at = start + Math.min(1, Math.max(0, fraction)) * (end - start)
  return samples.filter(s => s.observed_at >= start && s.observed_at <= end).reduce<PopulationSample | undefined>((closest, sample) => !closest || Math.abs(sample.observed_at - at) < Math.abs(closest.observed_at - at) ? sample : closest, undefined)
}
export function populationSegments(samples: PopulationSample[], start: number, end: number) {
  const visible = samples.filter(s => s.observed_at >= start && s.observed_at <= end)
  const maximum = Math.max(1, ...visible.flatMap(s => [s.clients ?? 0, s.capacity ?? 0]))
  const segments: { x: number; y: number; sample: PopulationSample }[][] = []
  let previous = 0, current: typeof segments[number] = []
  for (const sample of visible) {
    if (sample.status !== 'online' || sample.clients === null || !Number.isFinite(sample.clients) || sample.clients < 0) { current = []; previous = 0; continue }
    if (!current.length || sample.observed_at - previous > 90000) { current = []; segments.push(current) }
    current.push({ x: (sample.observed_at - start) / Math.max(1, end - start) * 1000, y: 112 - sample.clients / maximum * 100, sample })
    previous = sample.observed_at
  }
  return { segments, maximum }
}

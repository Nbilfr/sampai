// The same delays as internal/retry/retry.go, in seconds. The server adds up
// to 20% at random; the drawings leave that out.
export type ScheduleName = 'standar' | 'cepat'

const m = 60
const h = 3600

export const delays: Record<ScheduleName, number[]> = {
  standar: [5, 5 * m, 30 * m, 2 * h, 5 * h, 10 * h, 14 * h, 20 * h, 24 * h],
  cepat: [2, 5, 10, 20, 40],
}

/** Seconds after the start at which each attempt is made. */
export function attemptTimes(name: ScheduleName): number[] {
  const out = [0]
  for (const d of delays[name]) out.push(out.at(-1)! + d)
  return out
}

/** Planned attempts after the next one, given the current schedule position. */
export function upcoming(name: ScheduleName, step: number, next: number): number[] {
  const out = [next]
  for (const d of delays[name].slice(step)) out.push(out.at(-1)! + d)
  return out
}

/** Which attempt gets through when the receiver is down for `outage` seconds. */
export function outcome(name: ScheduleName, outage: number): { failed: number[]; arrived: number | null } {
  const times = attemptTimes(name)
  const i = times.findIndex((t) => t >= outage)
  return i < 0 ? { failed: times, arrived: null } : { failed: times.slice(0, i), arrived: times[i]! }
}

/** Position from 0 to 1 on an axis that gives seconds and days equal room. */
export function position(seconds: number, end: number): number {
  return Math.min(1, Math.log1p(Math.max(0, seconds)) / Math.log1p(Math.max(1, end)))
}

const marks: [number, string][] = [
  [0, '0'], [2, '2 dtk'], [5, '5 dtk'], [15, '15 dtk'], [30, '30 dtk'], [m, '1 mnt'], [2 * m, '2 mnt'], [5 * m, '5 mnt'],
  [15 * m, '15 mnt'], [35 * m, '35 mnt'], [h, '1 jam'], [3 * h, '3 jam'], [8 * h, '8 jam'], [24 * h, '1 hari'], [72 * h, '3 hari'], [14 * 24 * h, '14 hari'],
]

/** Axis labels that fit, at least `gap` apart. */
export function axis(end: number, gap: number): { at: number; label: string }[] {
  const out: { at: number; label: string }[] = []
  for (const [s, label] of marks) {
    const at = position(s, end)
    if (s <= end && (out.length === 0 || at - out.at(-1)!.at >= gap)) out.push({ at, label })
  }
  return out
}

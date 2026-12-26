import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { attemptTimes, axis, delays, outcome, position, upcoming } from './schedule.ts'

test('jadwal sama dengan yang dipakai server', () => {
  const go = readFileSync(new URL('../../internal/retry/retry.go', import.meta.url), 'utf8')
  const unit = { Second: 1, Minute: 60, Hour: 3600 }
  const lists = [...go.matchAll(/Delays: \[\]time\.Duration\{([^}]*)\}/g)].map((x) =>
    [...x[1]!.matchAll(/(\d+) \* time\.(Second|Minute|Hour)/g)].map((d) => Number(d[1]) * unit[d[2] as keyof typeof unit]),
  )
  assert.deepEqual(lists, [delays.standar, delays.cepat])
})

test('gangguan menentukan percobaan yang berhasil', () => {
  assert.deepEqual(outcome('standar', 0), { failed: [], arrived: 0 })
  assert.deepEqual(outcome('standar', 1800), { failed: [0, 5, 305], arrived: 2105 })
  assert.equal(outcome('standar', 80 * 3600).arrived, null)
  assert.equal(attemptTimes('standar').at(-1), 75 * 3600 + 35 * 60 + 5)
})

test('sisa jadwal mengikuti posisi sekarang', () => {
  assert.deepEqual(upcoming('cepat', 3, 100), [100, 120, 160])
  assert.deepEqual(upcoming('cepat', 5, 100), [100])
})

test('sumbu tidak tumpang tindih dan tetap di dalam batas', () => {
  for (const end of [10, 77, 272105, 2e6]) {
    const a = axis(end, 0.1)
    assert.ok(a.length > 2)
    a.slice(1).forEach((x, i) => assert.ok(x.at - a[i]!.at >= 0.1 && x.at <= 1))
  }
  assert.equal(position(-5, 100), 0)
  assert.equal(position(500, 100), 1)
})

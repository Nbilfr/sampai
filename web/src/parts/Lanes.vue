<script setup lang="ts">
import { computed } from 'vue'
import type { Endpoint, Overview } from '../api'
import { ms, num, percent, span } from '../format'
import EndpointState from './EndpointState.vue'

const props = defineProps<{ data: Overview; endpoints: Endpoint[]; base: string }>()

interface Bar { age: number; ok: number; failed: number }
const lanes = computed(() => {
  // One scale for all lanes, so their heights can be compared.
  const top = Math.max(1, ...props.data.buckets.map((b) => Math.max(b.ok, b.failed)))
  return props.endpoints.map((e) => {
    const bars: Bar[] = props.data.buckets.filter((b) => b.endpoint === e.id)
    const ok = bars.reduce((s, b) => s + b.ok, 0)
    const all = ok + bars.reduce((s, b) => s + b.failed, 0)
    return { e, bars, ok, all, h: (n: number) => (n === 0 ? 0 : 3 + (n / top) * 25) }
  })
})
const left = (age: number) => ((props.data.slices - 1 - age) / props.data.slices) * 1000
const width = computed(() => 1000 / props.data.slices)
const slice = computed(() => props.data.seconds / props.data.slices)
</script>
<template>
  <div class="label">
    <div class="legend row">
      <span><i class="ok" /> diterima</span><span><i class="bad" /> gagal</span>
      <span class="soft">satu batang = {{ span(slice) }}</span>
    </div>
    <RouterLink v-for="l in lanes" :key="l.e.id" :to="`${base}/tujuan/${l.e.id}`" class="lane">
      <div class="who"><b>{{ l.e.description }}</b><EndpointState :e="l.e" /></div>
      <svg viewBox="0 0 1000 64" preserveAspectRatio="none" role="img" :aria-label="`${l.ok} dari ${l.all} percobaan diterima`">
        <line x1="0" x2="1000" y1="32" y2="32" />
        <g v-for="b in l.bars" :key="b.age">
          <title>{{ b.age === 0 ? 'Baru saja' : span(b.age * slice) + ' lalu' }}: {{ b.ok }} diterima, {{ b.failed }} gagal</title>
          <rect class="hit" :x="left(b.age)" y="0" :width="width" height="64" />
          <rect class="ok" :x="left(b.age) + width * .12" :y="31 - l.h(b.ok)" :width="width * .76" :height="l.h(b.ok)" />
          <rect class="bad" :x="left(b.age) + width * .12" y="33" :width="width * .76" :height="l.h(b.failed)" />
        </g>
      </svg>
      <div class="sum num">
        <b>{{ l.all ? percent(l.ok, l.all) : 'Belum ada' }}</b>
        <span class="soft">{{ l.all ? `${num(l.ok)} dari ${num(l.all)} diterima` : 'percobaan' }}</span>
        <span v-if="l.e.p95 !== null" class="soft">p95 {{ ms(l.e.p95) }}</span>
      </div>
    </RouterLink>
    <div class="time soft"><span>{{ span(data.seconds) }} lalu</span><span>sekarang</span></div>
  </div>
</template>
<style scoped>
.legend { padding: 9px 20px; gap: 18px; font-size: .9rem; border-bottom: 2px solid var(--ink); }
.legend i { display: inline-block; width: 11px; height: 11px; vertical-align: -1px; }
.ok { fill: var(--ok); }
.bad { fill: var(--bad); }
i.ok { background: var(--ok); }
i.bad { background: var(--bad); }
.lane { display: grid; grid-template-columns: 210px 1fr 150px; gap: 20px; align-items: center; padding: 10px 20px; text-decoration: none; }
.lane + .lane { border-top: 1px solid var(--line); }
.lane:hover { background: #f3f4f7; }
.who { display: grid; gap: 5px; justify-items: start; min-width: 0; }
.who b { overflow-wrap: anywhere; line-height: 1.25; }
svg { width: 100%; height: 64px; display: block; }
line { stroke: var(--ink); stroke-width: 1; vector-effect: non-scaling-stroke; }
.hit { fill: transparent; }
g:hover .hit { fill: #15171c14; }
.sum { display: grid; font-size: .9rem; line-height: 1.35; }
.sum b { font-size: 1.15rem; font-stretch: 86%; }
.time { display: flex; justify-content: space-between; margin: 0 190px 0 250px; padding-bottom: 9px; font-size: .84rem; }
@media (max-width: 800px) {
  .lane { grid-template-columns: 1fr auto; gap: 8px 14px; padding: 12px 14px; }
  .lane svg { grid-column: 1 / -1; grid-row: 2; height: 52px; }
  .sum { text-align: right; }
  .time { margin: 0 14px; }
  .legend { padding: 9px 14px; }
}
</style>

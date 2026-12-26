<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { span } from '../format'
import { axis, position } from '../schedule'

const props = withDefaults(defineProps<{
  /** Seconds since the message was sent. */
  attempts: { at: number; ok: boolean }[]
  planned?: number[]
  end: number
  /** Shaded stretch, for example an outage. */
  down?: number
  now?: number
}>(), { planned: () => [], down: 0, now: undefined })

const pct = (s: number) => `${position(s, props.end) * 100}%`
// Labels need about 56 pixels each.
const width = ref(1000)
const box = useTemplateRef<HTMLElement>('box')
const watcher = new ResizeObserver((e) => (width.value = e[0]!.contentRect.width))
onMounted(() => {
  width.value = box.value!.clientWidth
  watcher.observe(box.value!)
})
onBeforeUnmount(() => watcher.disconnect())
const labels = computed(() => axis(props.end, Math.max(0.07, 56 / width.value)))
const text = computed(() => {
  const parts = props.attempts.map((a, i) => `percobaan ${i + 1} ${a.ok ? 'diterima' : 'gagal'} setelah ${span(a.at)}`)
  if (props.planned[0] !== undefined) parts.push(`berikutnya setelah ${span(props.planned[0])}`)
  return parts.join(', ')
})
</script>

<template>
  <div ref="box" class="strip" role="img" :aria-label="text">
    <div class="track">
      <i v-if="down > 0" class="down" :style="{ width: pct(down) }" />
      <i v-if="now !== undefined" class="now" :style="{ left: pct(now) }" />
      <i v-for="(p, i) in planned" :key="'p' + i" class="mark plan" :class="{ next: i === 0 }" :style="{ left: pct(p) }" />
      <i v-for="(a, i) in attempts" :key="i" class="mark" :class="a.ok ? 'ok' : 'bad'" :style="{ left: pct(a.at) }" />
    </div>
    <div class="axis">
      <span v-for="l in labels" :key="l.label" :class="{ first: l.at === 0, last: l.at > .97 }" :style="{ left: `${l.at * 100}%` }">{{ l.label }}</span>
    </div>
  </div>
</template>

<style scoped>
.strip { padding: 0 8px; }
.track { position: relative; height: 46px; border-bottom: 2px solid var(--ink); }
.down { position: absolute; inset: 0 auto 0 -8px; padding-right: 8px; box-sizing: content-box; background: repeating-linear-gradient(135deg, #15171c1f 0 2px, transparent 2px 8px); border-right: 1.5px dashed var(--ink); padding-right: 6px; }
.now { position: absolute; top: 0; bottom: -5px; width: 0; border-left: 1.5px dotted var(--ink); }
.mark { position: absolute; bottom: 0; width: 8px; height: 24px; margin-left: -4px; box-sizing: border-box; }
.bad { background: var(--bad); }
.ok { background: var(--ok); height: 40px; width: 12px; margin-left: -6px; }
.plan { border: 1.5px solid #8b919c; border-bottom: 0; height: 14px; }
.next { border-color: var(--ink); height: 24px; background: var(--paper); }
.axis { position: relative; height: 1.6em; margin-top: 5px; font-size: .8rem; font-stretch: 86%; color: var(--soft); font-variant-numeric: tabular-nums; }
.axis span { position: absolute; transform: translateX(-50%); white-space: nowrap; }
.axis .first { transform: translateX(-4px); }
.axis .last { transform: translateX(calc(-100% + 6px)); }
</style>

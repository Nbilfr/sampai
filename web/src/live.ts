import { onScopeDispose, ref, watch, type Ref } from 'vue'
import { message } from './api'

/** Ticks once a second while mounted, for countdowns. */
export function useNow(): Ref<number> {
  const now = ref(Date.now())
  const t = setInterval(() => (now.value = Date.now()), 1000)
  onScopeDispose(() => clearInterval(t))
  return now
}

const listeners = new Set<() => void>()
export const online = ref(true)

/**
 * Opens one event stream for the app and tells every open view about changes.
 * A hidden tab gives its stream up: over HTTP/1.1 a browser allows six
 * connections per site, and idle tabs would use them all.
 */
export function connect(appId: Ref<string>) {
  let source: EventSource | undefined

  function close() {
    source?.close()
    source = undefined
  }
  function open() {
    close()
    if (!appId.value || document.hidden) return
    source = new EventSource(`/api/apps/${appId.value}/live`)
    source.addEventListener('berubah', () => listeners.forEach((f) => f()))
    source.onopen = () => {
      // Whatever changed while there was no stream.
      listeners.forEach((f) => f())
      online.value = true
    }
    source.onerror = () => (online.value = false)
  }
  function visibility() {
    if (document.hidden) close()
    else if (!source) open()
  }
  const stop = watch(appId, open, { immediate: true })
  document.addEventListener('visibilitychange', visibility)
  window.addEventListener('pagehide', close)
  window.addEventListener('pageshow', visibility)
  onScopeDispose(() => {
    stop()
    close()
    document.removeEventListener('visibilitychange', visibility)
    window.removeEventListener('pagehide', close)
    window.removeEventListener('pageshow', visibility)
  })
}

/**
 * Loads data and loads it again when the app changes on the server or a
 * dependency changes. Answers that arrive out of order are dropped.
 */
export function useLive<T>(load: () => Promise<T>, deps: () => unknown = () => null) {
  const data = ref<T | null>(null) as Ref<T | null>
  const error = ref('')
  let newest = 0
  let running = false
  let again = false

  async function reload() {
    if (running) {
      again = true
      return
    }
    running = true
    const turn = ++newest
    try {
      const v = await load()
      if (turn === newest) {
        data.value = v
        error.value = ''
      }
    } catch (e) {
      if (turn === newest) error.value = message(e)
    }
    running = false
    if (again) {
      again = false
      void reload()
    }
  }
  watch(deps, () => {
    newest++ // an answer still on its way belongs to the old dependencies
    void reload()
  }, { immediate: true })
  listeners.add(reload)
  onScopeDispose(() => {
    newest++
    listeners.delete(reload)
  })
  return { data, error, reload }
}

import { computed, reactive } from 'vue'
import { get, type Me, type Role } from './api'

export const session = reactive({
  me: null as Me | null,
  appId: '',
})

export async function refresh() {
  session.me = await get<Me>('/me')
}

export const team = computed(() => session.me?.teams?.find((t) => t.apps.some((a) => a.id === session.appId)) ?? null)
export const app = computed(() => team.value?.apps.find((a) => a.id === session.appId) ?? null)

const rank: Record<Role, number> = { pembaca: 1, pengembang: 2, pengelola: 3, pemilik: 4 }
export const can = (min: Role, role: Role | undefined = team.value?.role) => role !== undefined && rank[role] >= rank[min]

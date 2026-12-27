import type { ScheduleName } from './schedule'

export type Role = 'pembaca' | 'pengembang' | 'pengelola' | 'pemilik'
export type EndpointStatus = 'belum' | 'aktif' | 'jeda' | 'mati'
export type DeliveryStatus = 'menunggu' | 'mengirim' | 'sampai' | 'gagal' | 'batal'
export type ReceiverMode = 'terima' | 'tolak' | 'lambat' | 'sibuk' | 'acak'

export interface App { id: string; team: string; name: string; schedule: ScheduleName }
export interface Team { id: string; name: string; role: Role; expires_at: string | null; apps: App[] }
export interface User { id: string; email: string | null; name: string }
export interface Me { user: User | null; teams?: Team[]; guests: boolean; sign_up: boolean; public_url: string }

export type Kind = 'webhook' | 'discord' | 'telegram'
export interface Endpoint {
  id: string; kind: Kind; place: string; hold_until: string | null; url: string; description: string; event_types: string[]; status: EndpointStatus; status_reason: string
  max_concurrency: number; failures: number; open_until: string | null; failing_since: string | null
  old_secret_until: string | null; created_at: string; receiver: ReceiverMode | null; receiver_token: string | null
  waiting: number; failed: number; attempts: number; succeeded: number; p95: number | null
}
export interface Overview {
  messages: number; delivered: number; waiting: number; failed: number; attempts: number; succeeded: number
  p50: number | null; p95: number | null; types: string[]; slices: number; seconds: number
  buckets: { endpoint: string; age: number; ok: number; failed: number }[]
}
export interface MessageRow {
  id: string; type: string; title: string; created_at: string; total: number; delivered: number; waiting: number; failed: number; attempts: number
}
export interface Attempt {
  number: number; started_at: string; duration_ms: number; status_code: number | null; error: string; response: string; ok: boolean
}
export interface Delivery {
  id: string; endpoint: string; kind: Kind; url: string; endpoint_status: EndpointStatus; open_until: string | null; hold_until: string | null; status: DeliveryStatus
  attempts: number; step: number; next_at: string; finished_at: string | null; created_at: string; log: Attempt[]
}
export interface MessageDetail {
  id: string; type: string; title: string; created_at: string; idempotency_key: string | null; body: unknown; schedule: ScheduleName; deliveries: Delivery[]
}
export interface Source {
  id: string; url: string; last_at: string | null; last_type: string; last_repo: string; rejected_at: string | null; old_secret_until: string | null
}
export interface FoundChats { bot: string; chats: { id: string; name: string; type: 'private' | 'group' | 'supergroup' | 'channel' }[] }
export interface FrontMessage {
  type: string; title: string; url: string; lines: { code: string; url: string; text: string }[]; created_at: string; schedule: ScheduleName
  deliveries: { kind: Kind; status: DeliveryStatus; finished_at: string | null; attempts: { at: number; ok: boolean }[] }[]
}
export interface Receipt { id: number; webhook_id: string; event_type: string; signature_ok: boolean; repeat: boolean; responded: number; at: string }
export interface ApiKey { id: string; name: string; hint: string; created_at: string; last_used_at: string | null }
export interface Member { id: string; name: string; email: string | null; role: Role; joined_at: string }
export interface Invite { id: string; role: Role; expires_at: string; team: string }
export interface AuditEntry { id: number; name: string | null; action: string; subject: string; at: string }

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export async function call<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('/api' + path, {
      method,
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'jaringan', 'Server tidak bisa dihubungi. Periksa koneksimu.')
  }
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => null)
  if (!res.ok) throw new ApiError(res.status, data?.error?.code ?? '', data?.error?.message ?? `Server menjawab ${res.status}.`)
  return data as T
}

export const get = <T>(path: string) => call<T>('GET', path)
export const post = <T = void>(path: string, body?: unknown) => call<T>('POST', path, body)

export const message = (e: unknown) => (e instanceof Error ? e.message : String(e))

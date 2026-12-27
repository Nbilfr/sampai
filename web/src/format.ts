const number = new Intl.NumberFormat('id-ID')
const clock = new Intl.DateTimeFormat('id-ID', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
const day = new Intl.DateTimeFormat('id-ID', { day: 'numeric', month: 'short' })
const full = new Intl.DateTimeFormat('id-ID', { dateStyle: 'long', timeStyle: 'medium' })

export const num = (n: number) => number.format(n)

export function time(iso: string): string {
  const d = new Date(iso)
  return (d.toDateString() === new Date().toDateString() ? '' : day.format(d) + ' ') + clock.format(d)
}
export const fullTime = (iso: string) => full.format(new Date(iso))

export function ms(v: number): string {
  return v < 1000 ? `${Math.round(v)} md` : `${number.format(Math.round(v / 100) / 10)} dtk`
}

/** A span with its two largest units: 2 jam 35 menit. */
export function span(seconds: number): string {
  let s = Math.max(0, Math.round(seconds))
  const parts: string[] = []
  for (const [size, unit] of [[86400, 'hari'], [3600, 'jam'], [60, 'menit'], [1, 'detik']] as const) {
    const n = Math.floor(s / size)
    s -= n * size
    if (n > 0) parts.push(`${n} ${unit}`)
    else if (parts.length > 0) break
    if (parts.length === 2) break
  }
  return parts.join(' ') || '0 detik'
}

export const percent = (part: number, whole: number) =>
  whole === 0 ? '' : `${number.format(Math.floor((part / whole) * 1000) / 10)}%`

export const errors: Record<string, string> = {
  'alamat': 'Alamat tidak bisa dibaca',
  'alamat-internal': 'Alamat internal, diblokir',
  'dns': 'Domain tidak ditemukan',
  'batas-waktu': 'Tidak menjawab dalam 15 detik',
  'tls': 'Sertifikat HTTPS bermasalah',
  'ditolak': 'Koneksi ditolak',
  'koneksi': 'Koneksi terputus',
  'isi': 'Isi pesan tidak bisa diubah',
  'pekerja-hilang': 'Pekerja berhenti di tengah kiriman',
}

export const modes = {
  terima: ['Terima', 'Menjawab 200 dalam sekejap.'],
  lambat: ['Lambat', 'Menjawab 200 setelah 1,5 sampai 3 detik.'],
  acak: ['Acak', 'Setengah dari permintaan dijawab 502.'],
  sibuk: ['Sibuk', 'Menjawab 429 dan minta ditunggu 15 detik.'],
  tolak: ['Rusak', 'Selalu menjawab 500.'],
} as const

export const statusText = { menunggu: 'Menunggu', mengirim: 'Mengirim', sampai: 'Sampai', gagal: 'Gagal', batal: 'Batal' } as const
export const kinds = { webhook: 'Server', discord: 'Discord', telegram: 'Telegram' } as const
/** Where an endpoint sends to, in a few words. */
export const where = (e: { kind: keyof typeof kinds; url: string; place?: string }) =>
  e.kind === 'webhook' ? host(e.url) : kinds[e.kind] + (e.place ? `, ${e.place}` : '')
export const host = (url: string) => {
  try {
    const u = new URL(url)
    return u.host + (u.pathname.length > 24 ? u.pathname.slice(0, 22) + '…' : u.pathname)
  } catch {
    return url
  }
}

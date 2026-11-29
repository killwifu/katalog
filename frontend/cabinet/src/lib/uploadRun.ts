import { api } from '../api'
import { bump } from './inflight'
import { reportError } from './errorReport'
import { ALBUM_GONE, createPhotoUppy, QUOTA_REASONS } from './uppy'

// Ровно то, что принимает сервер (см. ограничения в uppy.ts и maxFileSize
// в photos_handlers.go). Проверяем ещё при выборе файла: продавец должен
// увидеть, что снимок не подходит, до того как нажмёт «Загрузить».
export const MAX_FILE_MB = 10
const ACCEPT_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/heic', 'image/heif']
const ACCEPT_EXT = /\.(jpe?g|png|webp|heic|heif)$/i
export const ACCEPT_ATTR = ACCEPT_TYPES.join(',')
export const FORMATS_HINT = `JPEG, PNG, WebP, HEIC · до ${MAX_FILE_MB} МБ на одно фото`

// rejectReason — почему файл не загрузится; пусто, если подходит.
// Тип у HEIC браузеры часто не проставляют, поэтому смотрим и расширение.
export function rejectReason(file: File): string {
  if (!ACCEPT_TYPES.includes(file.type) && !ACCEPT_EXT.test(file.name)) return 'Формат не поддерживается'
  if (file.size > MAX_FILE_MB * 1024 * 1024) return `Больше ${MAX_FILE_MB} МБ`
  if (file.size === 0) return 'Пустой файл'
  return ''
}

// Почему файлы не подошли, с числом по каждой причине: «больше 10 МБ — 3,
// формат не поддерживается — 2». Одна причина — без числа.
export function rejectSummary(files: File[]): string {
  const count = new Map<string, number>()
  for (const f of files) {
    const r = rejectReason(f)
    if (r) count.set(r, (count.get(r) ?? 0) + 1)
  }
  const lower = (r: string) => r.charAt(0).toLowerCase() + r.slice(1)
  return [...count].map(([r, n]) => (count.size === 1 ? lower(r) : `${lower(r)} — ${n}`)).join(', ')
}

export type RunFile = { key: string; file: File }

export type RunResult = {
  ok: string[]
  failed: { key: string; message: string }[]
  // Причина отказа по тарифу: повторять загрузку бессмысленно, пока
  // продавец не освободит место или не сменит тариф.
  quota?: string
  stopped: boolean
}

type RunOptions = {
  shopId: string
  albumId: string
  files: RunFile[]
  signal: AbortSignal
  onProgress: (key: string, percent: number) => void
  onUploaded?: () => void
  onConfirmed: () => void
}

// Повтор после потерянного ответа confirm не создаёт дубликат и не расходует квоту снова.
const pendingConfirm = new WeakMap<Blob, Map<string, string>>()

// uploadToAlbum грузит пачку в один альбом тем же конструктором, что и
// страница альбома: presign, ограничения и подтверждение обязаны совпадать.
// Остановка через signal отменяет передачу, но ждёт подтверждения доехавших файлов.
export function uploadToAlbum({ shopId, albumId, files, signal, onProgress, onUploaded, onConfirmed }: RunOptions): Promise<RunResult> {
  return new Promise((resolve) => {
    const ok: string[] = []
    const uploaded = new Map<string, string>()
    const failed: { key: string; message: string }[] = []
    let quota: string | undefined
    const keyOf = new Map<string, string>()
    const destination = `${shopId}/${albumId}`
    let left = files.length
    bump(left)
    const settle = () => {
      if (left > 0) {
        left--
        bump(-1)
      }
    }
    const markUploaded = (key: string, photoId: string) => {
      if (uploaded.has(key)) return
      uploaded.set(key, photoId)
      onUploaded?.()
    }

    const { uppy, confirmUploaded } = createPhotoUppy({ shopId, albumId })

    let settled = false
    const finish = async (stopped: boolean) => {
      if (settled) return
      settled = true
      signal.removeEventListener('abort', onAbort)
      uppy.cancelAll()
      const results = await confirmUploaded(files.flatMap(({ key }) => uploaded.get(key) ?? []))
      for (const { key, file } of files) {
        const photoId = uploaded.get(key)
        if (!photoId) continue
        const result = results.find((r) => r.photo_id === photoId)
        if (result?.status === 'processing' || result?.status === 'ready') {
          ok.push(key)
          pendingConfirm.get(file)?.delete(destination)
        } else {
          if (result?.status === 'failed' || result?.code === 'not_found' || result?.code === 'object_not_uploaded') {
            pendingConfirm.get(file)?.delete(destination)
            if (result.code === 'object_not_uploaded') {
              try { await api.deletePhoto(photoId) } catch (e) { reportError(e) }
            }
          }
          const reason = result?.code && QUOTA_REASONS[result.code]
          if (reason) quota = reason
          failed.push({ key, message: reason || 'Не удалось подтвердить загрузку. Попробуйте ещё раз' })
        }
      }
      try {
        if (uploaded.size > 0) await onConfirmed()
      } catch (e) {
        reportError(e)
      } finally {
        bump(-left)
        left = 0
        uppy.destroy()
        resolve({ ok, failed, quota, stopped: stopped || signal.aborted })
      }
    }
    const onAbort = () => { void finish(true) }

    for (const { key, file } of files) {
      try {
        const photoId = pendingConfirm.get(file)?.get(destination)
        if (photoId) {
          markUploaded(key, photoId)
          settle()
          onProgress(key, 100)
          continue
        }
        const id = uppy.addFile({ name: file.name, type: file.type, data: file })
        keyOf.set(id, key)
      } catch (e) {
        failed.push({ key, message: e instanceof Error ? e.message : 'Файл не подходит' })
        settle()
      }
    }

    uppy.on('upload-progress', (file, progress) => {
      const key = file && keyOf.get(file.id)
      if (!key || !progress.bytesTotal) return
      onProgress(key, Math.round((progress.bytesUploaded / progress.bytesTotal) * 100))
    })
    uppy.on('upload-success', (file) => {
      if (!file) return
      const key = keyOf.get(file.id)
      if (!key) return
      const photoId = file.meta.photoId
      if (typeof photoId === 'string') {
        const targets = pendingConfirm.get(file.data) ?? new Map<string, string>()
        targets.set(destination, photoId)
        pendingConfirm.set(file.data, targets)
        markUploaded(key, photoId)
      }
      settle()
      onProgress(key, 100)
    })
    uppy.on('upload-error', (file, error) => {
      const key = file && keyOf.get(file.id)
      if (!key) return
      const reason = Object.values(QUOTA_REASONS).find((r) => error.message.includes(r))
      if (reason) quota = reason
      failed.push({ key, message: reason ?? (error.message.includes(ALBUM_GONE) ? ALBUM_GONE : 'Ошибка сети') })
      settle()
    })

    if (signal.aborted || keyOf.size === 0) {
      void finish(signal.aborted)
      return
    }
    signal.addEventListener('abort', onAbort)
    // После отмены обещание upload() может не завершиться вовсе, поэтому
    // итог отдаёт finish, а не оно само.
    uppy.upload().then(
      () => finish(false),
      () => finish(signal.aborted),
    )
  })
}

export function formatMB(bytes: number): string {
  if (bytes === 0) return '0 КБ'
  const mb = bytes / (1024 * 1024)
  // Мелкие файлы в мегабайтах давали «0,0 МБ» — выглядит как пустой файл.
  if (mb < 0.1) return `${Math.max(1, Math.round(bytes / 1024))} КБ`
  return `${mb >= 100 ? Math.round(mb) : mb.toFixed(1).replace('.', ',')} МБ`
}

// plural(5, 'альбом', 'альбома', 'альбомов') → «альбомов».
export function plural(n: number, one: string, few: string, many: string): string {
  const d = n % 10
  const h = n % 100
  if (d === 1 && h !== 11) return one
  if (d >= 2 && d <= 4 && (h < 12 || h > 14)) return few
  return many
}

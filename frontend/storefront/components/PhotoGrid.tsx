'use client'

import { ImageOff } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { AlbumPage, PhotoPublic, ShopPublic } from '@/lib/api'

// Сетка фото альбома (макет 15): все фото одной сеткой, следующие порции
// подгружаются при прокрутке; клик — просмотр. Покупателю уходят только
// WebP-деривативы (srcset), скачивания нет.
//
// Откуда брать следующие порции: открытый альбом — с витрины
// (/{shop}/{album}/photos, тот же data cache, что у страницы, Postgres на
// горячем пути не трогаем); закрытый паролем — из API с пропуском.
export type PhotoSource = { shopSlug: string; albumSlug: string; albumId: string; token?: string }

async function fetchPhotos(src: PhotoSource, page: number): Promise<PhotoPublic[] | null> {
  const url = src.token
    ? `/api/v1/public/shops/${encodeURIComponent(src.shopSlug)}/albums/${encodeURIComponent(src.albumId)}?page=${page}`
    : `/${encodeURIComponent(src.shopSlug)}/${encodeURIComponent(src.albumSlug)}/photos?page=${page}`
  try {
    const res = await fetch(url, src.token ? { headers: { 'X-Album-Token': src.token }, cache: 'no-store' } : undefined)
    if (!res.ok) return null
    const data = (await res.json()) as Pick<AlbumPage, 'photos'> & { album?: { locked?: boolean } }
    return data.album?.locked ? null : data.photos
  } catch {
    return null
  }
}

type Props = {
  photos: PhotoPublic[]
  total: number
  perPage: number
  shop: ShopPublic
  albumTitle: string
  source: PhotoSource
}

export function PhotoGrid({ photos: first, total, perPage, shop, albumTitle, source }: Props) {
  const [photos, setPhotos] = useState(first)
  const [openIndex, setOpenIndex] = useState<number | null>(null)
  const [Lightbox, setLightbox] = useState<typeof import('./PhotoLightbox').PhotoLightbox | null>(null)
  const [viewerError, setViewerError] = useState(false)
  const viewerOpen = openIndex !== null
  const loadViewer = async () => {
    setViewerError(false)
    try {
      const module = await import('./PhotoLightbox')
      setLightbox(() => module.PhotoLightbox)
    } catch {
      setViewerError(true)
    }
  }
  useEffect(() => {
    if (viewerOpen && !Lightbox) void loadViewer()
  }, [viewerOpen, Lightbox])
  const [loadError, setLoadError] = useState(false)
  const [failedImages, setFailedImages] = useState<Set<string>>(() => new Set())
  const wantedIndex = useRef<number | null>(null)
  const navigation = useRef(0)
  const syncPhoto = useRef<(() => Promise<void>) | null>(null)
  const loading = useRef<Promise<PhotoPublic[]> | null>(null)
  const sentinel = useRef<HTMLDivElement>(null)
  const grid = useRef<HTMLUListElement>(null)
  const hasMore = photos.length < total
  // Открытое фото живёт в адресе (?p=) и в истории: ссылку на товар можно
  // переслать, а «Назад» на Android закрывает просмотр, а не уводит из магазина.
  const pushed = useRef(false)

  // Актуальный список для обработчиков, подписанных один раз (popstate).
  const list = useRef(first)
  list.current = photos
  const loadMore = useCallback(async (): Promise<PhotoPublic[]> => {
    if (loading.current) return loading.current
    const pending = (async () => {
      const have = list.current
      const next = await fetchPhotos(source, Math.floor(have.length / perPage) + 1)
      if (!next || next.length === 0) {
        setLoadError(true)
        return have
      }
      const seen = new Set(have.map((p) => p.id))
      const merged = [...have, ...next.filter((p) => !seen.has(p.id))]
      setLoadError(merged.length === have.length)
      list.current = merged
      setPhotos(merged)
      return merged
    })()
    loading.current = pending
    try {
      return await pending
    } finally {
      loading.current = null
    }
  }, [perPage, source])

  // Ошибка могла случиться до гидратации, когда onError ещё не подписан.
  useEffect(() => {
    const failed = [...(grid.current?.querySelectorAll<HTMLImageElement>('img') ?? [])]
      .filter((img) => img.complete && img.currentSrc && img.naturalWidth === 0)
      .map((img) => img.dataset.photoId!)
    if (failed.length) setFailedImages((ids) => new Set([...ids, ...failed]))
  }, [photos])

  // Подгрузка при прокрутке: за экран до конца сетки.
  useEffect(() => {
    const el = sentinel.current
    if (!el || !hasMore) return
    const io = new IntersectionObserver((entries) => entries[0].isIntersecting && void loadMore(), {
      rootMargin: '800px 0px',
    })
    io.observe(el)
    return () => io.disconnect()
  }, [hasMore, loadMore])

  // ?p= из адреса: фото может лежать дальше первой порции — догружаем.
  useEffect(() => {
    let alive = true
    const sync = async () => {
      const seq = ++navigation.current
      const id = new URLSearchParams(location.search).get('p')
      let have = list.current
      let i = id ? have.findIndex((p) => p.id === id) : -1
      while (id && i < 0 && have.length < total) {
        const more = await loadMore()
        if (more.length === have.length) break
        have = more
        i = have.findIndex((p) => p.id === id)
      }
      if (!alive || seq !== navigation.current) return
      if (i < 0) pushed.current = false
      setOpenIndex(i >= 0 ? i : null)
    }
    syncPhoto.current = sync
    void sync()
    addEventListener('popstate', sync)
    return () => {
      alive = false
      syncPhoto.current = null
      removeEventListener('popstate', sync)
    }
    // Только на вход и на «Назад»: дальнейшие порции просмотр не трогают.
  }, [])

  const putInUrl = (index: number, items: PhotoPublic[], mode: 'push' | 'replace') => {
    const params = new URLSearchParams(location.search)
    params.set('p', items[index].id)
    const url = `${location.pathname}?${params.toString()}`
    if (mode === 'push') history.pushState(null, '', url)
    else history.replaceState(null, '', url)
    setOpenIndex(index)
  }

  const open = (index: number) => {
    navigation.current++
    wantedIndex.current = null
    if (!viewerOpen) pushed.current = true
    putInUrl(index, photos, viewerOpen ? 'replace' : 'push')
  }

  const navigate = async (index: number) => {
    const seq = ++navigation.current
    wantedIndex.current = index
    const target = ((index % total) + total) % total
    let items = list.current
    while (target >= items.length) {
      const more = await loadMore()
      if (seq !== navigation.current || more.length === items.length) return
      items = more
    }
    putInUrl(target, items, 'replace')
  }

  const retry = () => {
    if (wantedIndex.current !== null) void navigate(wantedIndex.current)
    else if (new URLSearchParams(location.search).has('p')) void syncPhoto.current?.()
    else void loadMore()
  }

  const close = () => {
    navigation.current++
    wantedIndex.current = null
    // Просмотр открыт по прямой ссылке — уходить назад некуда: чистим адрес.
    if (!pushed.current) {
      const params = new URLSearchParams(location.search)
      params.delete('p')
      const q = params.toString()
      history.replaceState(null, '', location.pathname + (q ? `?${q}` : ''))
      setOpenIndex(null)
      return
    }
    history.back()
  }

  if (photos.length === 0) {
    return <p className="empty">В этом альбоме пока нет фото.</p>
  }
  return (
    <>
      <ul className="photo-grid" ref={grid}>
        {photos.map((p, i) => (
          <li key={p.id} className="photo-card">
            <button type="button" className="photo-open" onClick={(event) => {
              event.currentTarget.focus()
              open(i)
            }}>
              {failedImages.has(p.id) ? (
                <span className="photo-unavailable"><ImageOff size={24} aria-hidden="true" /><span className="sr-only">Фото не загрузилось</span></span>
              ) : <img
                data-photo-id={p.id}
                onError={() => setFailedImages((ids) => new Set(ids).add(p.id))}
                src={p.urls.small}
                srcSet={`${p.urls.small} 500w, ${p.urls.medium} 800w`}
                sizes="(max-width: 640px) 33vw, (max-width: 1199px) 20vw, 186px"
                width={p.width || undefined}
                height={p.height || undefined}
                loading={i < 12 ? 'eager' : 'lazy'}
                decoding="async"
                alt={p.caption || 'Фото товара'}
              />}
            </button>
            {p.caption && <p className="caption">{p.caption}</p>}
          </li>
        ))}
      </ul>
      {loadError && openIndex === null && (
        <p role="alert">Не удалось загрузить фото. <button type="button" className="btn btn--ghost" onClick={retry}>Повторить</button></p>
      )}
      {hasMore && <div ref={sentinel} className="photo-more" aria-hidden="true" />}
      {openIndex !== null && photos[openIndex] && (Lightbox ? (
        <Lightbox
          photos={photos}
          index={openIndex}
          total={total}
          shop={shop}
          albumTitle={albumTitle}
          shopSlug={source.shopSlug}
          albumToken={source.token}
          loadError={loadError}
          onRetry={retry}
          onNavigate={(i) => void navigate(i)}
          onClose={close}
        />
      ) : (
        <p role={viewerError ? 'alert' : 'status'}>
          {viewerError ? 'Не удалось открыть фото. Проверьте интернет.' : 'Загрузка фото…'}
          {viewerError && <button type="button" className="btn btn--ghost" onClick={() => void loadViewer()}>Повторить</button>}
          <button type="button" className="btn btn--ghost" onClick={close}>Отмена</button>
        </p>
      ))}
    </>
  )
}

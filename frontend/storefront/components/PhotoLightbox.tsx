'use client'

import { ChevronLeft, ChevronRight, ImageOff, Link2, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { PhotoPublic, ShopPublic } from '@/lib/api'
import { messageText } from '@/lib/links'
import { ContactMenu } from './ContactMenu'
import { MoreMenu } from './MoreMenu'
import { copyText, useToast } from './Toast'

export function PhotoLightbox({
  photos,
  index,
  total,
  shop,
  albumTitle,
  shopSlug,
  albumToken,
  loadError,
  onRetry,
  onNavigate,
  onClose,
}: {
  photos: PhotoPublic[]
  index: number
  total: number
  shop: ShopPublic
  albumTitle: string
  shopSlug: string
  albumToken?: string
  loadError: boolean
  onRetry: () => void
  onNavigate: (i: number) => void
  onClose: () => void
}) {
  const photo = photos[index]
  const body = useRef<HTMLDivElement>(null)
  const thumbs = useRef<HTMLDivElement>(null)
  const touch = useRef<{ x: number; y: number } | null>(null)
  // Увеличение по клику (на телефоне — щипком, его даёт браузер).
  const [zoom, setZoom] = useState<string | null>(null)
  const [failedPhoto, setFailedPhoto] = useState<string | null>(null)
  const [imageRetry, setImageRetry] = useState<{ photoId: string; at: number }>()
  const [toast, show] = useToast()
  const prev = useCallback(() => onNavigate(index - 1), [index, onNavigate])
  const next = useCallback(() => onNavigate(index + 1), [index, onNavigate])

  useEffect(() => setZoom(null), [index])

  // Возврат фокуса и блокировка прокрутки — ровно на монтирование.
  useEffect(() => {
    const returnTo = document.activeElement as HTMLElement | null
    document.body.style.overflow = 'hidden'
    body.current?.querySelector<HTMLElement>('.lb-close')?.focus()
    return () => {
      document.body.style.overflow = ''
      returnTo?.focus()
    }
  }, [])

  // Текущее превью — в видимой части ленты.
  useEffect(() => {
    thumbs.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'center' })
  }, [index])

  // Клавиатура: Esc, стрелки и запирание таба внутри окна.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // Открыто окно жалобы: клавиши его (Esc, стрелки в поле, фокус держит
      // сам <dialog>), просмотр их не трогает.
      if (body.current?.querySelector('dialog[open]')) return
      // Esc в открытом списке каналов или меню «⋯» закрывает только его.
      if (e.key === 'Escape' && !body.current?.querySelector('.sfpop, .sfmore__menu')) onClose()
      if (e.key === 'ArrowLeft') prev()
      if (e.key === 'ArrowRight') next()
      if (e.key !== 'Tab' || !body.current) return
      // Кнопка связи в шапке или внизу скрыта в зависимости от ширины экрана.
      const items = [...body.current.querySelectorAll<HTMLElement>('a[href], button:not(:disabled)')]
        .filter((item) => item.getClientRects().length > 0)
      if (items.length === 0) return
      const first = items[0]
      const last = items[items.length - 1]
      const active = document.activeElement
      if (e.shiftKey && (active === first || !body.current.contains(active))) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && (active === last || !body.current.contains(active))) {
        e.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose, prev, next])

  const imageSource = (url: string) => {
    if (imageRetry?.photoId !== photo.id) return url
    // Media responses can be cached even when the file was temporarily unavailable.
    const source = new URL(url, location.href)
    source.searchParams.set('retry', String(imageRetry.at))
    return source.href
  }
  const link = photoLink(photo.id)
  // В сообщение — ссылка на это фото (макет 15), подпись — если есть.
  const caption = photo.caption.trim()
  const text = messageText(shop.msg_template, caption ? `${caption}\n${link}` : link)
  const contact = (cls: string) => (
    <ContactMenu shop={shop} text={text} photoId={photo.id} about="фото" className={cls} />
  )

  return (
    <div className="lightbox" role="dialog" aria-modal="true" aria-label={photo.caption || 'Фото товара'} ref={body}>
      <div className="lb-top">
        <div className="lb-title">
          <b>{albumTitle}</b>
          <span>
            {index + 1} из {total}
          </span>
        </div>
        <div className="lb-actions">
          {contact('lb-write')}
          <button
            type="button"
            className="lb-icon"
            aria-label="Скопировать ссылку на фото"
            onClick={() => void copyText(link).then((ok) => show(ok ? 'Ссылка на фото скопирована' : 'Не удалось скопировать ссылку'))}
          >
            <Link2 size={18} strokeWidth={1.8} aria-hidden="true" />
          </button>
          <MoreMenu
            target={{ slug: shopSlug, kind: 'photo', id: photo.id, name: albumTitle, position: `${index + 1} из ${total}`, token: albumToken }}
            className="lb-more"
            onSent={show}
          />
          <button type="button" className="lb-icon lb-close" onClick={onClose} aria-label="Закрыть">
            <X size={18} strokeWidth={1.8} aria-hidden="true" />
          </button>
        </div>
      </div>
      {toast && <div className="lb-toast">{toast}</div>}
      <div
        className="lb-stage"
        onClick={(e) => e.target === e.currentTarget && onClose()}
        onTouchStart={(e) => {
          touch.current = e.touches.length === 1 && !zoom ? { x: e.touches[0].clientX, y: e.touches[0].clientY } : null
        }}
        onTouchEnd={(e) => {
          const t = touch.current
          touch.current = null
          // Щипок или увеличенное фото — не листаем.
          if (!t || zoom || (window.visualViewport && window.visualViewport.scale > 1.01)) return
          const dx = e.changedTouches[0].clientX - t.x
          const dy = e.changedTouches[0].clientY - t.y
          if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy)) {
            if (dx < 0) next()
            else prev()
          } else if (dy > 90 && dy > Math.abs(dx)) onClose()
        }}
      >
        {total > 1 && (
          <button type="button" className="lb-nav lb-prev" onClick={prev} aria-label="Назад">
            <ChevronLeft size={22} strokeWidth={1.8} aria-hidden="true" />
          </button>
        )}
        {failedPhoto === photo.id ? (
          <div className="photo-unavailable photo-unavailable--viewer" role="alert">
            <ImageOff size={40} aria-hidden="true" />
            <p>Фото не загрузилось</p>
            <button type="button" className="btn btn--ghost photo-retry" onClick={() => {
              setImageRetry({ photoId: photo.id, at: Date.now() })
              setFailedPhoto(null)
            }}>Повторить</button>
          </div>
        ) : <img
          onError={() => setFailedPhoto(photo.id)}
          key={photo.id}
          src={imageSource(photo.urls.large)}
          srcSet={`${imageSource(photo.urls.medium)} 800w, ${imageSource(photo.urls.large)} 1600w`}
          sizes="(max-width: 640px) 100vw, 70vw"
          alt={photo.caption || 'Фото товара'}
          className={zoom ? 'is-zoomed' : undefined}
          style={zoom ? { transformOrigin: zoom } : undefined}
          onClick={(e) => {
            if (zoom) return setZoom(null)
            const img = e.currentTarget
            const r = img.getBoundingClientRect()
            const x = e.clientX - r.left
            const y = e.clientY - r.top
            // Ignore taps in the margins left by object-fit: contain.
            const scale = Math.min(r.width / img.naturalWidth, r.height / img.naturalHeight)
            if (Math.abs(x - r.width / 2) > img.naturalWidth * scale / 2 ||
                Math.abs(y - r.height / 2) > img.naturalHeight * scale / 2) return
            setZoom(`${(x / r.width) * 100}% ${(y / r.height) * 100}%`)
          }}
        />}
        {total > 1 && (
          <button type="button" className="lb-nav lb-next" onClick={next} aria-label="Вперёд">
            <ChevronRight size={22} strokeWidth={1.8} aria-hidden="true" />
          </button>
        )}
      </div>
      {loadError && <p className="lb-caption" role="alert">Не удалось загрузить фото. <button type="button" className="btn btn--ghost" onClick={onRetry}>Повторить</button></p>}
      {photo.caption && <p className="lb-caption">{photo.caption}</p>}
      {photos.length > 1 && (
        <div className="lb-thumbs" ref={thumbs}>
          {photos.map((p, i) => (
            <button
              key={p.id}
              type="button"
              aria-current={i === index ? 'true' : undefined}
              aria-label={`Фото ${i + 1}`}
              onClick={() => onNavigate(i)}
            >
              <img src={p.urls.small} alt="" loading="lazy" decoding="async" />
            </button>
          ))}
        </div>
      )}
      <div className="lb-bottom">{contact('lb-write lb-write--block')}</div>
    </div>
  )
}

function photoLink(id: string): string {
  if (typeof window === 'undefined') return ''
  return `${location.origin}${location.pathname}?p=${encodeURIComponent(id)}`
}

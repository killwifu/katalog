'use client'

import { X } from 'lucide-react'
import { useRouter } from 'next/navigation'
import { useEffect, useRef } from 'react'

// Поиск альбомов и подписей фотографий. Результаты обновляются по мере
// ввода: через паузу в наборе уходим на /{slug}/search?q=… (сервер отдаёт
// готовую сетку). Без JS остаётся обычная GET-форма по Enter. from — откуда
// пришли: «Сбросить поиск», крестик и очищенное поле возвращают туда.
const DELAY = 300
// Шапка витрины — часть страницы, а не общего layout: при переходе
// с главной на /search поле монтируется заново. Путь назначения позволяет
// вернуть фокус и каретку только на странице, куда ведёт поиск.
const KEEP_FOCUS = 'search-focus'

export function SearchForm({ slug, initial, from }: { slug: string; initial?: string; from: string }) {
  const router = useRouter()
  const input = useRef<HTMLInputElement>(null)
  const timer = useRef<number>()
  const action = `/${encodeURIComponent(slug)}/search`
  const draftKey = `search-draft:${slug}`

  useEffect(() => {
    let keep = false
    try {
      keep = sessionStorage.getItem(KEEP_FOCUS) === location.pathname
      sessionStorage.removeItem(KEEP_FOCUS)
    } catch {}
    const el = input.current
    // До гидрации браузер меняет поле без вызова React onChange.
    if (el && el.value !== (initial ?? '')) {
      onInput(el.value)
    } else if (keep && el) {
      el.focus()
      try {
        const draft = sessionStorage.getItem(draftKey)
        if (draft !== null) {
          el.value = draft
          onInput(draft)
        }
      } catch {}
      el.setSelectionRange(el.value.length, el.value.length)
    }
    const onResetClick = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
        return
      }
      if (event.target instanceof Element && event.target.closest('[data-search-reset]')) {
        window.clearTimeout(timer.current)
      }
    }
    if (initial) document.addEventListener('click', onResetClick)
    return () => {
      window.clearTimeout(timer.current)
      document.removeEventListener('click', onResetClick)
    }
  }, [])

  function onInput(value: string) {
    try { sessionStorage.setItem(draftKey, value) } catch {}
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => {
      const q = value.trim()
      if (q === (initial ?? '')) return
      const href = q ? `${action}?q=${encodeURIComponent(q)}&from=${encodeURIComponent(from)}` : from
      try {
        const destination = new URL(href, location.origin).pathname
        if (destination !== location.pathname) sessionStorage.setItem(KEEP_FOCUS, destination)
      } catch {}
      // Первый символ на обычной странице — новая запись в истории («Назад»
      // вернёт на витрину), дальнейший набор её только уточняет.
      if (initial) router.replace(href, { scroll: false })
      else router.push(href, { scroll: false })
    }, DELAY)
  }

  return (
    <form className="search-form" action={action} method="get" onSubmit={() => window.clearTimeout(timer.current)}>
      <input
        ref={input}
        type="search"
        name="q"
        defaultValue={initial ?? ''}
        onChange={(e) => onInput(e.target.value)}
        placeholder="Альбом, товар или артикул"
        maxLength={100}
        required
        aria-label="Поиск по альбомам и подписям фото"
      />
      <input type="hidden" name="from" value={from} />
      {initial && (
        <a className="search-form__clear" href={from} aria-label="Сбросить поиск" data-search-reset>
          <X size={16} strokeWidth={1.6} aria-hidden="true" />
        </a>
      )}
      {/* Кнопки в макете нет. Сама кнопка остаётся для скринридера
          и для клавиатуры телефона («Найти»). */}
      <button type="submit" className="sr-only">
        Найти
      </button>
    </form>
  )
}

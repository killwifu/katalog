'use client'

import { X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { CategoryPublic } from '@/lib/api'

const chevron = (
  <svg width="10" height="6" viewBox="0 0 10 6" aria-hidden="true">
    <path d="M1 1l4 4 4-4" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </svg>
)

// «Категории» в меню витрины (макет 15). Одна разметка — три поведения:
//   десктоп — наведение открывает список, клик оставляет его открытым;
//   планшет — по нажатию, подкатегории раскрываются стрелкой в списке;
//   телефон — нижняя шторка, подкатегории так же стрелкой.
// Различия — в CSS (hover и ширина), здесь только «открыто/закрыто».
// Клиентский компонент: закрытие по Esc и по нажатию мимо на <details>
// не сделать, а шторка без этого запирает покупателя.
export function CategoryDropdown({
  shopSlug,
  categories,
  active,
}: {
  shopSlug: string
  categories: CategoryPublic[]
  active: boolean
}) {
  const [opening, setOpening] = useState<'hover' | 'click'>()
  const open = Boolean(opening)
  const [expanded, setExpanded] = useState<string | null>(null)
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      // Фокус — обратно на «Категории», иначе он пропадает вместе со списком.
      if (root.current?.contains(document.activeElement)) trigger.current?.focus()
      setOpening(undefined)
    }
    const onDown = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpening(undefined)
    }
    document.addEventListener('keydown', onKey)
    document.addEventListener('pointerdown', onDown)
    return () => {
      document.removeEventListener('keydown', onKey)
      document.removeEventListener('pointerdown', onDown)
    }
  }, [open])

  const base = `/${encodeURIComponent(shopSlug)}/c/`
  const roots = categories.filter((c) => !c.parent_slug)
  // Наведение открывает список только там, где оно есть: на тач-экране
  // браузер шлёт mouseenter перед click, и список открывался бы и тут же
  // закрывался нажатием.
  const hoverable = () => window.matchMedia('(hover: hover) and (min-width: 1025px)').matches

  return (
    <div
      ref={root}
      className={`catdd${open ? ' is-open' : ''}`}
      onBlur={(e) => {
        if (open && e.relatedTarget && !e.currentTarget.contains(e.relatedTarget)) setOpening(undefined)
      }}
      onMouseEnter={() => {
        if (!open && hoverable()) {
          setExpanded(null)
          setOpening('hover')
        }
      }}
      onMouseLeave={() => opening === 'hover' && setOpening(undefined)}
    >
      <button
        ref={trigger}
        type="button"
        className="shop-tab catdd__btn"
        aria-expanded={open}
        aria-haspopup="true"
        data-active={active || undefined}
        onClick={() => setOpening(opening === 'click' ? undefined : 'click')}
      >
        Категории
        {chevron}
      </button>
      {open && (
        <>
          <div className="catdd__shade" onClick={() => setOpening(undefined)} />
          <div className="catdd__panel" role="group" aria-label="Категории">
            <div className="catdd__head">
              <strong>Категории</strong>
              <button
                type="button"
                onClick={() => {
                  trigger.current?.focus()
                  setOpening(undefined)
                }}
                aria-label="Закрыть"
              >
                <X size={20} strokeWidth={1.6} aria-hidden="true" />
              </button>
            </div>
            <ul>
              {roots.map((c) => {
                const children = categories.filter((s) => s.parent_slug === c.slug)
                const isOpen = expanded === c.slug
                return (
                  <li key={c.slug} className={isOpen ? 'is-expanded' : undefined}>
                    <div className="catdd__row">
                      <a href={base + encodeURIComponent(c.slug)}>
                        <span>{c.title}</span>
                        <span className="catdd__n">{c.album_count}</span>
                      </a>
                      {children.length > 0 && (
                        <button
                          type="button"
                          className="catdd__more"
                          aria-expanded={isOpen}
                          aria-label={`Подкатегории «${c.title}»`}
                          onClick={() => setExpanded(isOpen ? null : c.slug)}
                        >
                          {chevron}
                        </button>
                      )}
                    </div>
                    {children.length > 0 && (
                      <ul className="catdd__sub">
                        {children.map((s) => (
                          <li key={s.slug}>
                            <a href={base + encodeURIComponent(s.slug)}>
                              <span>{s.title}</span>
                              <span className="catdd__n">{s.album_count}</span>
                            </a>
                          </li>
                        ))}
                      </ul>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        </>
      )}
    </div>
  )
}

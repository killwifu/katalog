'use client'

import { useEffect } from 'react'

// JS-ошибки витрины в Sentry. Бюджет — 100 КБ JS на страницу, поэтому ни
// SDK, ни запроса за DSN до первой ошибки нет: при ней берём DSN у API
// (/api/v1/public/config, пустой — отчёты выключены), грузим SDK отдельным
// чанком и отправляем её. Дальнейшие ошибки ловит уже сам SDK.
//
// Наружу не уходят IP, cookies, заголовки, тела запросов и query-строки.

export function ErrorReporter() {
  useEffect(() => {
    const onError = (e: Event) => {
      window.removeEventListener('error', onError)
      window.removeEventListener('unhandledrejection', onError)
      const error = e instanceof PromiseRejectionEvent ? e.reason : (e as ErrorEvent).error
      void import('@/lib/reportError').then(({ reportError }) => reportError(error)).catch(() => {})
    }
    window.addEventListener('error', onError)
    window.addEventListener('unhandledrejection', onError)
    return () => {
      window.removeEventListener('error', onError)
      window.removeEventListener('unhandledrejection', onError)
    }
  }, [])
  return null
}

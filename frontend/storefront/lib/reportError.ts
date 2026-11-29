import type { Breadcrumb, ErrorEvent as SentryEvent } from '@sentry/browser'

const noQuery = (u: string) => u.split('?')[0]

function stripEvent(e: SentryEvent): SentryEvent {
  if (e.request?.url) e.request.url = noQuery(e.request.url)
  return e
}

function stripBreadcrumb(b: Breadcrumb): Breadcrumb {
  for (const k of ['url', 'from', 'to']) {
    if (typeof b.data?.[k] === 'string') b.data[k] = noQuery(b.data[k])
  }
  return b
}

export async function reportError(error: unknown) {
  try {
    const r = await fetch('/api/v1/public/config')
    const c = r.ok ? ((await r.json()) as { sentry_dsn: string }) : null
    if (!c?.sentry_dsn) return
    const S = await import('@sentry/browser')
    S.init({
      dsn: c.sentry_dsn,
      initialScope: { tags: { component: 'storefront' } },
      dataCollection: {
        userInfo: false,
        cookies: false,
        httpHeaders: false,
        httpBodies: [],
        urlQueryParams: false,
      },
      beforeSend: stripEvent,
      beforeBreadcrumb: stripBreadcrumb,
    })
    S.captureException(error)
  } catch {
    // Отчёт об ошибке не должен ломать страницу.
  }
}

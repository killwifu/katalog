type MetrikaWindow = Window & {
  ym?: (id: number, method: string, ...args: unknown[]) => void
}

let lastView: string | undefined
let config: Promise<number | undefined> | undefined

async function loadCounter() {
  const response = await fetch('/t')
  if (response.status !== 200) return
  const { counterId } = await response.json()
  if (Number.isSafeInteger(counterId) && counterId > 0) return counterId as number
}

// Загружается только при включённом счётчике. Query и hash не отправляем:
// в них могут быть поисковые запросы и токены доступа.
export async function trackPage(pathname: string, isActive: () => boolean) {
  const counterId = await (config ??= loadCounter())
  if (!counterId || !isActive()) return
  const browser = window as MetrikaWindow
  const queue: unknown[][] = []
  browser.ym ??= Object.assign((...args: unknown[]) => queue.push(args), { a: queue, l: Date.now() })
  const url = window.location.origin + pathname
  if (lastView === url) return
  if (!lastView) {
    browser.ym(counterId, 'init', {
      defer: true,
      webvisor: false,
      clickmap: false,
      trackLinks: false,
      disableYtm: true,
    })
  }
  browser.ym(counterId, 'hit', url, { referer: lastView, title: pathname })
  lastView = url
  // Очередь init/hit готова до загрузки tag.js.
  if (!document.querySelector('script[src="https://mc.yandex.ru/metrika/tag.js"]')) {
    const script = document.createElement('script')
    script.src = 'https://mc.yandex.ru/metrika/tag.js'
    script.async = true
    document.head.appendChild(script)
  }
}

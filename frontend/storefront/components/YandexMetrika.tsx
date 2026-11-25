'use client'

import { usePathname } from 'next/navigation'
import { useEffect, useState } from 'react'

export function YandexMetrika() {
  const pathname = usePathname()
  const [counterId, setCounterId] = useState<number>()

  useEffect(() => {
    const request = new AbortController()
    void fetch('/t', { signal: request.signal })
      .then(async (res) => {
        if (res.status !== 200) return
        const { counterId } = await res.json()
        if (request.signal.aborted || !Number.isSafeInteger(counterId) || counterId <= 0) return

        setCounterId(counterId)
      })
      .catch(() => {})
    return () => request.abort()
  }, [])

  useEffect(() => {
    if (!counterId || !pathname) return
    let active = true
    void import('@/lib/metrika').then(({ trackPage }) => {
      if (active) trackPage(counterId, pathname)
    }).catch(() => {})
    return () => { active = false }
  }, [counterId, pathname])

  return null
}

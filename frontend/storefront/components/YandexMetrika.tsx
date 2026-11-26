'use client'

import { usePathname } from 'next/navigation'
import { useEffect } from 'react'
import { useMetrikaConsent } from '@/lib/metrikaConsent'

export function YandexMetrika() {
  const pathname = usePathname()
  const consent = useMetrikaConsent()

  useEffect(() => {
    if (consent !== 'accepted' || !pathname) return
    let active = true
    void import('@/lib/metrika').then(({ trackPage }) => {
      if (active) return trackPage(pathname, () => active)
    }).catch(() => {})
    return () => { active = false }
  }, [consent, pathname])

  return null
}

import { useSyncExternalStore } from 'react'

type Decision = 'accepted' | 'rejected'

// The previous banner did not offer a choice and did not gate tracking.
const KEY = 'metrika-consent:v1'
let temporaryDecision: Decision | undefined

function getDecision(): Decision | null {
  if (temporaryDecision) return temporaryDecision
  try {
    const saved = localStorage.getItem(KEY)
    if (saved === 'accepted' || saved === 'rejected') return saved
  } catch {
    // Without a usable record, wait for an explicit choice.
  }
  return null
}

function subscribe(callback: () => void) {
  window.addEventListener(KEY, callback)
  window.addEventListener('storage', callback)
  return () => {
    window.removeEventListener(KEY, callback)
    window.removeEventListener('storage', callback)
  }
}

export function useMetrikaConsent() {
  return useSyncExternalStore(subscribe, getDecision, () => undefined)
}

export function saveMetrikaConsent(decision: Decision) {
  try {
    localStorage.setItem(KEY, decision)
  } catch {
    temporaryDecision = decision
  }
  window.dispatchEvent(new Event(KEY))
}

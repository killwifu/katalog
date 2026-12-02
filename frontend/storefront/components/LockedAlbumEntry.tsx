'use client'

import { lazy, Suspense, type ComponentProps } from 'react'

const LockedAlbum = lazy(async () => ({ default: (await import('./LockedAlbum')).LockedAlbum }))

// Only a locked album needs the password form and browser token checks.
export function LockedAlbumEntry(props: ComponentProps<typeof LockedAlbum>) {
  return (
    <Suspense fallback={<p className="empty">Открываем альбом…</p>}>
      <LockedAlbum {...props} />
    </Suspense>
  )
}

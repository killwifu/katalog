import type { Metadata } from 'next'
import { notFound, redirect } from 'next/navigation'
import { albumHref, getCategories, getShopPage, loadOrUnavailable, searchPhotos, withAlbumCounts } from '@/lib/api'
import { messageText } from '@/lib/links'
import { sortAlbums } from '@/lib/sort'
import { AlbumGrid } from '@/components/AlbumGrid'
import { ContactMenu } from '@/components/ContactMenu'
import { EmptyState } from '@/components/EmptyState'
import { albumsWord, ShopHeader } from '@/components/ShopHeader'
import { EmptyShop } from '@/components/ShopHome'
import { ShopUnavailable } from '@/components/ShopUnavailable'
import { TrackView } from '@/components/TrackView'

// Альбомы ищем по названиям, фотографии — публичным API по подписям.
// Оба ответа кешируются с тегом магазина; закрытые фото API не возвращает.

type Props = {
  params: { slug: string }
  searchParams: { q?: string | string[]; from?: string | string[] }
}

export function generateMetadata({ searchParams }: Props): Metadata {
  const q = Array.isArray(searchParams.q) ? searchParams.q[0] : searchParams.q
  return { title: q ? `Поиск «${q}»` : 'Поиск', robots: { index: false } }
}

export default async function SearchPage({ params, searchParams }: Props) {
  const { slug } = params
  const query = Array.isArray(searchParams.q) ? searchParams.q[0] : searchParams.q
  const q = Array.from((query ?? '').replaceAll('\0', '').trim()).slice(0, 100).join('')
  const returnTo = Array.isArray(searchParams.from) ? searchParams.from[0] : searchParams.from
  const base = `/${encodeURIComponent(slug)}`
  // «Сбросить поиск» возвращает на прежнюю вкладку — только внутри витрины.
  const from =
    returnTo && (returnTo === base || returnTo.startsWith(`${base}/`) || returnTo.startsWith(`${base}?`))
      ? returnTo
      : base
  if (!q) redirect(from)

  const res = await loadOrUnavailable(() => Promise.all([getShopPage(slug), getCategories(slug), searchPhotos(slug, q)]))
  if (!res.ok) return <ShopUnavailable payload={res.payload} />
  const [data, categories, matches] = res.data
  const photos = matches?.photos ?? []
  if (!data) notFound()
  const { shop } = data
  const top = data.albums.filter((a) => !a.parent_id)
  const needle = q.toLocaleLowerCase('ru')
  const found = sortAlbums(
    data.albums.filter((a) => a.title.toLocaleLowerCase('ru').includes(needle)),
    'new',
  )

  return (
    <main className="page">
      <TrackView shopId={shop.id} />
      <ShopHeader
        shop={shop}
        albumCount={top.length}
        nav={{
          tabs: data.tabs,
          categories: withAlbumCounts(categories ?? [], data.albums),
          active: '',
          empty: top.length === 0,
        }}
        search={q}
        from={from}
      />
      {top.length === 0 ? (
        <EmptyShop shop={shop} />
      ) : found.length === 0 && photos.length === 0 ? (
        <EmptyState
          icon="search"
          title={`Ничего не нашлось по «${q}»`}
          text="Проверьте написание или посмотрите все альбомы продавца. Если нужной вещи нет — спросите продавца, возможно, она есть в наличии."
        >
          <a className="btn btn--primary" href={`${base}/t/albums`}>
            Все альбомы
          </a>
          <ContactMenu shop={shop} text={messageText(shop.msg_template, '')} about="" variant="ghost" />
        </EmptyState>
      ) : (
        <>
          <div className="cathead cathead--all">
            <h2>Результаты по «{q}»</h2>
            <span>
              {found.length} {albumsWord(found.length)} · фото: {photos.length}
            </span>
            <a href={from} data-search-reset>Сбросить поиск</a>
          </div>
          {found.length > 0 && <AlbumGrid shopSlug={slug} albums={found} />}
          {photos.length > 0 && (
            <section className="section" aria-label="Найденные фотографии">
              <h2 className="section__head">Фото по подписи</h2>
              <ul className="photo-grid">
                {photos.map((photo, i) => {
                  const album = data.albums.find((a) => a.id === photo.album_id)
                  const href = album ? albumHref(slug, album) : `${base}/a/${encodeURIComponent(photo.album_id)}`
                  return (
                    <li className="photo-card" key={photo.id}>
                      <a className="photo-open" href={`${href}?p=${encodeURIComponent(photo.id)}`}>
                        <img
                          src={photo.urls.small}
                          srcSet={`${photo.urls.small} 500w, ${photo.urls.medium} 800w`}
                          sizes="(max-width: 640px) 33vw, (max-width: 1199px) 20vw, 186px"
                          width={photo.width || undefined}
                          height={photo.height || undefined}
                          loading={i < 12 ? 'eager' : 'lazy'}
                          decoding="async"
                          alt={photo.caption || 'Фото товара'}
                        />
                      </a>
                      <p className="caption">{photo.caption}</p>
                    </li>
                  )
                })}
              </ul>
            </section>
          )}
        </>
      )}
    </main>
  )
}

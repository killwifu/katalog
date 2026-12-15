import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type AdminComplaint, type AdminShop, errorText } from '../api'
import { Portal } from '../lib/Portal'
import { useDialogClose } from '../lib/useDialogClose'
import { PLAN_NAMES } from '../lib/plans'
import { ConfirmDialog } from './ConfirmDialog'

// Админ-зона: жалобы правообладателей и фото, помеченные стоп-словами.
// Доступ только для role=admin (бэкенд отвечает 404 остальным).

const STATUS_LABELS: Record<AdminComplaint['status'], string> = {
  open: 'Новая',
  in_review: 'В работе',
  resolved: 'Решена',
  rejected: 'Отклонена',
}

export function AdminPage() {
  const [tab, setTab] = useState<'overview' | 'complaints' | 'flagged' | 'sellers'>('overview')
  // Продавец, открывший адрес вручную, видел вкладки модерации и «Не удалось
  // загрузить сводку». Сервер и так отвечает 404 — говорим то же самое.
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  if (me.isPending) return <p className="text-ink-2">Загрузка…</p>
  if (me.data?.role !== 'admin') return <p className="text-ink-2">Страница не найдена.</p>
  return (
    <div>
      <div className="page__head">
        <h1>Платформа</h1>
      </div>
      <div className="mb-4 flex flex-wrap gap-2">
        <TabButton active={tab === 'overview'} onClick={() => setTab('overview')}>
          Сводка
        </TabButton>
        <TabButton active={tab === 'complaints'} onClick={() => setTab('complaints')}>
          Жалобы
        </TabButton>
        <TabButton active={tab === 'flagged'} onClick={() => setTab('flagged')}>
          Стоп-слова
        </TabButton>
        <TabButton active={tab === 'sellers'} onClick={() => setTab('sellers')}>
          Продавцы
        </TabButton>
      </div>
      {tab === 'overview' && <OverviewTab />}
      {tab === 'complaints' && <ComplaintsTab />}
      {tab === 'flagged' && <FlaggedTab />}
      {tab === 'sellers' && <SellersTab />}
    </div>
  )
}

function TabButton({
  active,
  onClick,
  children,
}: {
  active: boolean
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <button
      onClick={onClick}
      className={`rounded px-3 py-1.5 text-sm font-medium ${
        active ? 'bg-brand text-on-brand' : 'bg-white text-ink-2 border border-line-strong'
      }`}
    >
      {children}
    </button>
  )
}

// Действия модератора молча проваливались: он думал, что отработал жалобу,
// а запрос не прошёл. Один вывод на вкладку — показываем первую ошибку.
function ActionError({ of }: { of: { isError: boolean; error: Error | null }[] }) {
  const failed = of.find((m) => m.isError)
  if (!failed) return null
  return <p className="mb-3 text-sm text-danger" role="alert">{errorText(failed.error!)}</p>
}

function ComplaintsTab() {
  const queryClient = useQueryClient()
  const [status, setStatus] = useState('open')
  const [page, setPage] = useState(1)
  const complaints = useQuery({
    queryKey: ['admin', 'complaints', status, page],
    queryFn: () => api.adminListComplaints(status || undefined, page),
  })
  // Любое действие модератора меняет и сводку, и список продавцов
  // (блокировка), поэтому сбрасываем всю админ-зону, а не одну вкладку.
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ['admin'] })

  const setComplaintStatus = useMutation({
    mutationFn: ({ id, st }: { id: string; st: string }) =>
      api.adminSetComplaintStatus(id, st),
    onSuccess: refresh,
  })
  const blockPhoto = useMutation({
    mutationFn: ({ photoId, complaintId }: { photoId: string; complaintId: string }) =>
      api.adminBlockPhoto(photoId, complaintId),
    onSuccess: refresh,
  })
  const hideAlbum = useMutation({
    mutationFn: ({ albumId, complaintId }: { albumId: string; complaintId: string }) =>
      api.adminHideAlbum(albumId, complaintId),
    onSuccess: refresh,
  })
  const suspendShop = useMutation({
    mutationFn: ({ shopId, complaintId }: { shopId: string; complaintId: string }) =>
      api.adminSuspendShop(shopId, complaintId),
    onSuccess: refresh,
  })

  // Блокировка снимает с публикации весь магазин и пишет продавцу письмо —
  // одним случайным кликом такое делать нельзя.
  const [suspending, setSuspending] = useState<{ shopId: string; complaintId: string; slug: string | null } | null>(null)

  if (complaints.isPending) return <p className="text-ink-2">Загрузка…</p>
  if (complaints.isError) return <p className="text-danger" role="alert">Не удалось загрузить жалобы.</p>

  return (
    <div>
      <ActionError of={[setComplaintStatus, blockPhoto, hideAlbum, suspendShop]} />
      {suspending && (
        <ConfirmDialog
          title="Заблокировать магазин?"
          icon="warn"
          text={`Витрина ${suspending.slug ? `/${suspending.slug} ` : ''}перестанет открываться покупателям, продавцу уйдёт письмо. Снять блокировку можно на вкладке «Продавцы».`}
          confirmLabel="Заблокировать"
          onConfirm={() => {
            suspendShop.mutate({ shopId: suspending.shopId, complaintId: suspending.complaintId })
            setSuspending(null)
          }}
          onCancel={() => setSuspending(null)}
        />
      )}
      <select
        value={status}
        onChange={(e) => { setStatus(e.target.value); setPage(1) }}
        className="mb-4 rounded border border-line-strong px-2 py-1.5 text-sm"
      >
        <option value="open">Новые</option>
        <option value="in_review">В работе</option>
        <option value="resolved">Решённые</option>
        <option value="rejected">Отклонённые</option>
        <option value="">Все</option>
      </select>

      <nav aria-label="Страницы жалоб" className="mb-4 flex items-center gap-3">
        <button className="btn btn--ghost btn--sm" disabled={page === 1} onClick={() => setPage(page - 1)}>Назад</button>
        <span className="text-sm text-ink-2">Страница {page}</span>
        <button className="btn btn--ghost btn--sm" disabled={complaints.data.length < 200} onClick={() => setPage(page + 1)}>Далее</button>
      </nav>

      {complaints.data.length === 0 && <p className="text-ink-2">Жалоб нет.</p>}

      <ul className="space-y-3">
        {complaints.data.map((c) => (
          <li key={c.id} className="box">
            <div className="mb-1 flex items-center justify-between gap-2">
              <span className="text-sm font-medium text-ink">
                {STATUS_LABELS[c.status]} ·{' '}
                {new Date(c.created_at).toLocaleString('ru-RU')}
              </span>
              {c.shop_slug && (
                <a
                  href={`/${c.shop_slug}`}
                  target="_blank"
                  rel="noreferrer"
                  className="text-sm text-brand hover:underline"
                >
                  /{c.shop_slug}
                </a>
              )}
            </div>
            {c.target_type ? (
              <>
                <p className="mb-1 text-sm font-medium text-ink">
                  Жалоба покупателя на {TARGET_LABELS[c.target_type]}
                  {c.reason_code && ` · ${REASON_LABELS[c.reason_code]}`}
                </p>
                {/* Ссылку собрал сервер — по ней модератор открывает объект. */}
                <a
                  href={c.content_url}
                  target="_blank"
                  rel="noreferrer"
                  className="mb-1 block text-sm break-all text-brand hover:underline"
                >
                  {c.content_url}
                </a>
              </>
            ) : (
              <p className="mb-1 text-sm break-all text-ink-2">{c.content_url}</p>
            )}
            {c.reason && <p className="mb-2 text-sm whitespace-pre-wrap text-ink">{c.reason}</p>}
            <p className="mb-3 text-sm text-ink-2">
              Заявитель:{' '}
              {c.target_type
                ? 'аноним'
                : c.reporter_name
                  ? `${c.reporter_name} <${c.reporter_email}>`
                  : c.reporter_email}
            </p>
            <div className="flex flex-wrap gap-2 text-sm">
              {c.status === 'open' && (
                <ActionButton
                  onClick={() => setComplaintStatus.mutate({ id: c.id, st: 'in_review' })}
                >
                  В работу
                </ActionButton>
              )}
              {c.photo_id && (
                <ActionButton
                  danger
                  onClick={() =>
                    blockPhoto.mutate({ photoId: c.photo_id!, complaintId: c.id })
                  }
                >
                  Скрыть фото
                </ActionButton>
              )}
              {c.photo_album_id && (
                <ActionButton
                  danger
                  onClick={() =>
                    hideAlbum.mutate({ albumId: c.photo_album_id!, complaintId: c.id })
                  }
                >
                  Скрыть альбом
                </ActionButton>
              )}
              {c.shop_id && (
                <ActionButton
                  danger
                  onClick={() =>
                    setSuspending({ shopId: c.shop_id!, complaintId: c.id, slug: c.shop_slug })
                  }
                >
                  Заблокировать магазин
                </ActionButton>
              )}
              {(c.status === 'open' || c.status === 'in_review') && (
                <>
                  <ActionButton
                    onClick={() => setComplaintStatus.mutate({ id: c.id, st: 'resolved' })}
                  >
                    Решена
                  </ActionButton>
                  <ActionButton
                    onClick={() => setComplaintStatus.mutate({ id: c.id, st: 'rejected' })}
                  >
                    Отклонить
                  </ActionButton>
                </>
              )}
            </div>
          </li>
        ))}
      </ul>
    </div>
  )
}

// Жалобы покупателей с витрины (макет 15 · «Жалоба»).
const TARGET_LABELS: Record<NonNullable<AdminComplaint['target_type']>, string> = {
  shop: 'витрину',
  album: 'альбом',
  photo: 'фото',
}

const REASON_LABELS: Record<NonNullable<AdminComplaint['reason_code']>, string> = {
  prohibited: 'Запрещённые товары',
  violence: 'Насилие или жестокость',
  adult: 'Контент 18+',
  fraud: 'Мошенничество',
  counterfeit: 'Подделка или нарушение прав',
  hate: 'Оскорбления или ненависть',
  spam: 'Спам',
  other: 'Другое',
}

const PHOTO_STATUS_LABELS: Record<string, string> = {
  uploading: 'загружается',
  processing: 'обрабатывается',
  ready: 'на витрине',
  failed: 'не обработано',
  blocked: 'скрыто',
}

function FlaggedTab() {
  const queryClient = useQueryClient()
  const flagged = useQuery({
    queryKey: ['admin', 'flagged'],
    queryFn: api.adminListFlagged,
  })
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ['admin'] })
  const block = useMutation({
    mutationFn: (photoId: string) => api.adminBlockPhoto(photoId),
    onSuccess: refresh,
  })
  const unflag = useMutation({
    mutationFn: (photoId: string) => api.adminUnflagPhoto(photoId),
    onSuccess: refresh,
  })

  if (flagged.isPending) return <p className="text-ink-2">Загрузка…</p>
  if (flagged.isError) return <p className="text-danger" role="alert">Не удалось загрузить список.</p>
  if (flagged.data.length === 0)
    return <p className="text-ink-2">Нет фото на ручной проверке.</p>

  return (
    <ul className="space-y-3">
      <ActionError of={[block, unflag]} />
      {flagged.data.map((p) => (
        <li key={p.id} className="box">
          <div className="mb-1 flex items-center justify-between gap-2">
            <span className="text-sm text-ink-2">
              /{p.shop_slug} · {PHOTO_STATUS_LABELS[p.status] ?? p.status}
            </span>
          </div>
          <p className="mb-3 text-sm whitespace-pre-wrap text-ink">{p.caption}</p>
          <div className="flex gap-2 text-sm">
            <ActionButton danger onClick={() => block.mutate(p.id)}>
              Скрыть фото
            </ActionButton>
            <ActionButton onClick={() => unflag.mutate(p.id)}>Снять флаг</ActionButton>
          </div>
        </li>
      ))}
    </ul>
  )
}

function ActionButton({
  onClick,
  danger,
  children,
}: {
  onClick: () => void
  danger?: boolean
  children: React.ReactNode
}) {
  return (
    <button
      onClick={onClick}
      className={`rounded border px-3 py-1.5 font-medium ${
        danger
          ? 'border-line-strong text-danger'
          : 'border-line-strong text-ink-2 hover:bg-surface-alt'
      }`}
    >
      {children}
    </button>
  )
}

function formatBytes(bytes: number): string {
  const gb = 1024 ** 3
  return bytes >= gb ? `${(bytes / gb).toFixed(1)} ГБ` : `${Math.round(bytes / 1024 ** 2)} МБ`
}

function OverviewTab() {
  const q = useQuery({ queryKey: ['admin', 'overview'], queryFn: () => api.adminOverview() })
  if (q.isPending) return <p className="text-ink-2">Загрузка…</p>
  if (q.isError) return <p className="text-danger" role="alert">Не удалось загрузить сводку.</p>

  const cards = [
    { label: 'Активные магазины', value: String(q.data.active_shops) },
    { label: 'Скрыты за неоплату', value: String(q.data.suspended_shops) },
    { label: 'Фотографий', value: String(q.data.ready_photos) },
    { label: 'Открытых жалоб', value: String(q.data.open_complaints) },
    { label: 'Хранилище', value: formatBytes(q.data.storage_used) },
  ]
  return (
    <div className="grid gap-3 sm:grid-cols-3">
      {cards.map((c) => (
        <div key={c.label} className="rounded border border-line p-4">
          <div className="text-sm text-ink-2">{c.label}</div>
          <div className="text-2xl font-semibold text-ink">{c.value}</div>
        </div>
      ))}
      <section className="col-span-full rounded border border-line p-4">
        <h2 className="font-semibold text-ink">Презентация · 20 дней PRO</h2>
        <dl className="my-3 grid gap-3 sm:grid-cols-3">
          {[
            ['Все переходы', q.data.presentation_clicks],
            ['Уникальные браузеры', q.data.presentation_visitors],
            ['Завершённые регистрации', q.data.presentation_registrations],
          ].map(([label, count]) => (
            <div key={label}>
              <dt className="text-sm text-ink-2">{label}</dt>
              <dd className="text-2xl font-semibold text-ink">{count?.toLocaleString('ru-RU') ?? '—'}</dd>
            </div>
          ))}
        </dl>
        <p className="text-sm text-ink-2">
          Переходы и регистрации считаются с запуска ссылки. Регистрация засчитывается после подтверждения почты или создания аккаунта через соцсеть.
          Браузеры считаются по cookie с 16 декабря 2026 года. Один человек может использовать несколько браузеров.
        </p>
        {q.data.presentation_clicks === null && <p role="status">Счётчики переходов временно недоступны.</p>}
      </section>
    </div>
  )
}

// Продавцы отсортированы по числу жалоб: модератору важно отличить
// единичный случай от системы, а не листать список по алфавиту.
function SellersTab() {
  const queryClient = useQueryClient()
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState('')
  const [grantFor, setGrantFor] = useState<AdminShop | null>(null)
  const [grantDone, setGrantDone] = useState('')
  const q = useQuery({ queryKey: ['admin', 'shops', filter], queryFn: () => api.adminListShops(filter) })
  // Снятие блокировки: раньше её можно было только поставить, и ошибочная
  // блокировка означала мёртвый магазин без доступа к базе.
  const unsuspend = useMutation({
    mutationFn: (shopId: string) => api.adminUnsuspendShop(shopId),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['admin'] }),
  })
  return (
    <div>
      <form className="mb-4 flex flex-wrap items-end gap-2" onSubmit={(event) => {
        event.preventDefault()
        setFilter(search.trim())
      }}>
        <label className="field !mb-0">
          <span>Адрес витрины (slug) или почта продавца</span>
          <input className="inp" type="search" value={search} onChange={(event) => setSearch(event.currentTarget.value)} />
        </label>
        <button className="btn btn--ghost" type="submit">Найти</button>
      </form>
      {grantDone && <p className="mb-3 text-sm text-ink" role="status">{grantDone}</p>}
      <ActionError of={[unsuspend]} />
      {q.isPending ? (
        <p className="text-ink-2">Загрузка…</p>
      ) : q.isError ? (
        <p className="text-danger" role="alert">Не удалось загрузить продавцов.</p>
      ) : q.data.length === 0 ? (
        <p className="text-ink-2">{filter ? 'Продавцы не найдены.' : 'Продавцов пока нет.'}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-ink-2">
              <tr>
                <th className="py-2 pr-3">Магазин</th>
                <th className="py-2 pr-3">Почта</th>
                <th className="py-2 pr-3">Тариф</th>
                <th className="py-2 pr-3">Фото</th>
                <th className="py-2 pr-3">Место</th>
                <th className="py-2 pr-3">Жалобы</th>
                <th className="py-2 pr-3"></th>
              </tr>
            </thead>
            <tbody>
              {q.data.map((s) => (
                <tr key={s.id} className="border-t border-line">
                  <td className="py-2 pr-3">
                    <a href={`/${s.slug}`} target="_blank" rel="noopener noreferrer" className="text-brand hover:underline">
                      {s.name}
                    </a>
                    {/* Модераторская блокировка живёт в status, неоплата —
                        в billing_state. Раньше метка смотрела только на второе,
                        и заблокированный модератором магазин выглядел обычным. */}
                    {s.status === 'suspended' && (
                      <span className="ml-2 badge badge--warn">заблокирован</span>
                    )}
                    {s.status !== 'suspended' && s.billing_state === 'suspended' && (
                      <span className="ml-2 badge badge--warn">скрыт за неоплату</span>
                    )}
                  </td>
                  <td className="py-2 pr-3 text-ink-2">{s.email}</td>
                  <td className="py-2 pr-3 text-ink-2">
                    {PLAN_NAMES[s.plan]}
                    {s.paid_until && (
                      <span className="block whitespace-nowrap">до {new Date(s.paid_until).toLocaleDateString('ru-RU')}</span>
                    )}
                  </td>
                  <td className="py-2 pr-3 text-ink-2">{s.photos}</td>
                  <td className="py-2 pr-3 text-ink-2">{formatBytes(s.storage_used)}</td>
                  <td className={`py-2 pr-3 ${s.complaints > 0 ? 'font-medium text-danger' : 'text-ink-3'}`}>
                    {s.complaints}
                  </td>
                  <td className="py-2 pr-3">
                    {s.status === 'active' && (s.paid_until ? Date.parse(s.paid_until) <= q.dataUpdatedAt : s.plan === 'free') && (
                      <button
                        className="btn btn--ghost btn--sm whitespace-nowrap"
                        onClick={() => {
                          setGrantDone('')
                          setGrantFor(s)
                        }}
                      >
                        Выдать подписку
                      </button>
                    )}
                    {s.status === 'suspended' && (
                      <button
                        onClick={() => unsuspend.mutate(s.id)}
                        disabled={unsuspend.isPending}
                        className="btn btn--ghost btn--sm"
                      >
                        Разблокировать
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {grantFor && (
        <GrantSubscriptionDialog
          shop={grantFor}
          onClose={() => setGrantFor(null)}
          onGranted={() => {
            setGrantFor(null)
            setGrantDone(`Подписка выдана для «${grantFor.name}».`)
            void queryClient.invalidateQueries({ queryKey: ['admin', 'shops'] })
            void queryClient.invalidateQueries({ queryKey: ['shops'] })
            void queryClient.invalidateQueries({ queryKey: ['billing', grantFor.id] })
          }}
        />
      )}
    </div>
  )
}

const grantPlans = ['standard', 'pro', 'business'] as const
type GrantPlan = (typeof grantPlans)[number]

function GrantSubscriptionDialog({ shop, onClose, onGranted }: { shop: AdminShop; onClose: () => void; onGranted: () => void }) {
  const [plan, setPlan] = useState<GrantPlan>('standard')
  const [days, setDays] = useState('30')
  const grant = useMutation({
    mutationFn: () => api.adminGrantSubscription(shop.id, plan, Number(days)),
    onSuccess: onGranted,
  })
  const backdrop = useDialogClose(() => { if (!grant.isPending) onClose() })
  return (
    <Portal>
      <div className="modal__back" role="dialog" aria-modal="true" aria-label="Выдать подписку" {...backdrop}>
        <form className="modal modal--sm" onSubmit={(event) => {
          event.preventDefault()
          if (!grant.isPending) grant.mutate()
        }}>
          <div className="modal__head"><h2>Выдать подписку</h2></div>
          <div className="modal__body">
            <p>«{shop.name}» · /{shop.slug}</p>
            <label className="field !mb-0">
              <span>Тариф</span>
              <select className="inp" value={plan} onChange={(event) => setPlan(event.currentTarget.value as GrantPlan)} disabled={grant.isPending} autoFocus>
                {grantPlans.map((id) => <option key={id} value={id}>{PLAN_NAMES[id]}</option>)}
              </select>
            </label>
            <label className="field !mb-0">
              <span>Срок в днях</span>
              <input className="inp" type="number" min={1} max={365} step={1} required value={days}
                onChange={(event) => setDays(event.currentTarget.value)} disabled={grant.isPending} />
            </label>
            <ActionError of={[grant]} />
          </div>
          <div className="modal__foot">
            <button type="button" className="btn btn--ghost" onClick={onClose} disabled={grant.isPending}>Отмена</button>
            <button type="submit" className="btn btn--primary" disabled={grant.isPending}>
              {grant.isPending ? 'Выдаём…' : 'Выдать без оплаты'}
            </button>
          </div>
        </form>
      </div>
    </Portal>
  )
}

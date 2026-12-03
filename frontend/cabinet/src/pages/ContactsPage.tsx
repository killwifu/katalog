import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState, type FormEvent } from 'react'
import { api, ApiError, errorText, type ShopContacts } from '../api'
import avitoLogo from '../assets/contacts/avito.png'
import maxLogo from '../assets/contacts/max.png'
import telegramLogo from '../assets/contacts/telegram.png'
import whatsappLogo from '../assets/contacts/whatsapp.png'
import vkLogo from '../assets/oauth/vk.png'
import { useUnsavedGuard } from '../lib/useUnsavedGuard'
import { useShop } from './AppLayout'
import { Toast } from './Toast'

type Key = keyof ShopContacts

// Проверка формата — те же правила, что у сервера (contacts_validate.go):
// при уходе с поля и при «Сохранить» (макет 16 · «Ошибка формата»).
// Существование аккаунтов не проверяем.
function checkTelegram(v: string): string {
  if (/^\+\d{10,15}$/.test(v.replace(/^(?:https?:\/\/)?(?:www\.)?(?:t\.me|telegram\.me)\//i, ''))) return ''
  const nick = v.replace(/^(?:https?:\/\/)?(?:www\.)?(?:t\.me|telegram\.me)\//i, '').replace(/^@/, '').replace(/\/$/, '')
  if (!/^[A-Za-z][A-Za-z0-9_]*$/.test(nick)) return 'Только латиница, цифры и _, ник начинается с буквы'
  if (nick.length < 4 || nick.length > 32) return 'Ник — от 4 до 32 символов'
  return ''
}

function checkWhatsApp(v: string): string {
  const digits = v.replace(/\D/g, '')
  if (digits.length === 11 && digits.startsWith('8')) return 'Номер с кодом страны: 7…, а не 8…'
  if (digits.length < 10 || digits.length > 15) return 'Только цифры: код страны и номер, например 79991234567'
  return ''
}

const HOSTS: Record<'vk' | 'max', string[]> = {
  vk: ['vk.me', 'vk.com', 'm.vk.com'],
  max: ['max.ru', 'm.max.ru'],
}

function checkHandle(channel: 'vk' | 'max', v: string): string {
  const msg = channel === 'vk' ? 'Ник латиницей или ссылка на vk.com' : 'Ник латиницей или ссылка на max.ru'
  if (!/^https?:\/\//i.test(v)) return /^@?[A-Za-z0-9_.-]{2,64}$/.test(v) ? '' : msg
  try {
    return HOSTS[channel].includes(new URL(v).hostname.toLowerCase()) ? '' : msg
  } catch {
    return msg
  }
}

function checkAvito(v: string): string {
  return /^(?:https?:\/\/)?(?:www\.|m\.)?avito\.ru\/(?:user|brands)\/[A-Za-z0-9_.-]+(?:[/?#]\S*)?$/i.test(v)
    ? ''
    : 'Только ссылка на профиль или магазин: avito.ru/user/… или avito.ru/brands/…'
}

// Каналы в том же порядке, в каком витрина рисует кнопки покупателю.
const CHANNELS: { key: Key; label: string; logo: string; placeholder: string; hint: string; check: (v: string) => string }[] = [
  { key: 'telegram', label: 'Telegram', logo: telegramLogo, placeholder: 'Например, @seoulwear', hint: 'Можно ник, @ник или ссылку t.me/ник', check: checkTelegram },
  { key: 'whatsapp', label: 'WhatsApp', logo: whatsappLogo, placeholder: 'Например, 79991234567', hint: 'Только цифры, без плюса и пробелов', check: checkWhatsApp },
  { key: 'vk', label: 'VK', logo: vkLogo, placeholder: 'Например, https://vk.com/seoulwear', hint: 'Предзаполнить текст сообщения VK не позволяет', check: (v) => checkHandle('vk', v) },
  { key: 'max', label: 'MAX', logo: maxLogo, placeholder: 'Ник или ссылка на профиль', hint: '', check: (v) => checkHandle('max', v) },
  { key: 'avito', label: 'Авито', logo: avitoLogo, placeholder: 'Ссылка на профиль или магазин', hint: 'Только ссылка, например avito.ru/brands/ваш-магазин', check: checkAvito },
]

export function ContactsPage() {
  const shop = useShop()
  const queryClient = useQueryClient()
  const current = useQuery({ queryKey: ['shop', shop.id], queryFn: () => api.getShop(shop.id) })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })

  const [draft, setDraft] = useState<ShopContacts | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const [fullName, setFullName] = useState<string | null>(null)
  const [consent, setConsent] = useState<boolean | null>(null)
  // Ошибки показываем после ухода с поля или попытки сохранить.
  const [touched, setTouched] = useState<Partial<Record<Key, boolean>>>({})
  const [toast, setToast] = useState(false)
  const contacts = draft ?? current.data?.contacts ?? {}
  const settings = current.data?.settings ?? {}
  const messageValue = message ?? settings.msg_template ?? ''
  const publication = current.data?.contact_publication
  const version = publication?.document_version ?? ''
  const name = fullName ?? publication?.full_name ?? ''
  const detailsChanged = draft !== null || fullName !== null
  const accepted = consent ?? (!detailsChanged && Boolean(publication?.published))
  const value = (k: Key) => (contacts[k] ?? '').trim()
  const errors = Object.fromEntries(CHANNELS.map((c) => [c.key, value(c.key) ? c.check(value(c.key)) : ''])) as Record<Key, string>
  const filled = CHANNELS.filter((c) => value(c.key))
  const shown = filled.filter((c) => !errors[c.key])
  const hasErrors = shown.length !== filled.length
  const nameParts = name.trim().split(/\s+/u)
  const nameIsValid = nameParts.length >= 2 && nameParts.slice(0, 2).every((part) => /\p{L}/u.test(part))
  const canPublish = Boolean(version && me.data?.email_verified && accepted && nameIsValid && shown.length && !hasErrors)
  const clearContacts = draft !== null && filled.length === 0
  const revoke = Boolean(publication?.published && (consent === false || clearContacts))
  const publish = canPublish && (detailsChanged || consent === true)
  const dirty = detailsChanged || message !== null || consent !== null
  const messageOnly = !detailsChanged && consent === null && message !== null
  const canSave = revoke || (!hasErrors && (publish || clearContacts || messageOnly))
  const publicationAction = !revoke && !clearContacts && !messageOnly && (!publication?.published || detailsChanged || publish)

  const save = useMutation({
    mutationFn: () => api.updateContacts(shop.id, {
      ...(clearContacts || publish ? {
        contacts: Object.fromEntries(shown.map((channel) => [channel.key, value(channel.key)])),
      } : {}),
      ...(message !== null ? { settings: { msg_template: message.trim() } } : {}),
      contact_publication: publish
        ? { accepted: true, full_name: name.trim(), document_version: version, shop_url: publication?.shop_url ?? '' }
        : revoke ? { accepted: false } : undefined,
    }),
    onSuccess: (updated) => {
      queryClient.setQueryData(['shop', shop.id], updated)
      setMessage(null)
      setConsent(null)
      if (!revoke || clearContacts) {
        setDraft(null)
        setFullName(null)
        setTouched({})
      }
      setToast(true)
      void queryClient.invalidateQueries({ queryKey: ['shops'] })
    },
    onError: (error) => {
      if (error instanceof ApiError && ['contact_consent_changed', 'contact_scope_changed'].includes(error.code)) {
        setConsent(null)
        void queryClient.invalidateQueries({ queryKey: ['shop', shop.id] })
      }
    },
  })

  // Хуки до ранних return: иначе на втором рендере порядок хуков меняется
  // и страница падает целиком (React #310).
  useUnsavedGuard(dirty)
  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => setToast(false), 3000)
    return () => clearTimeout(t)
  }, [toast])

  if (current.isPending) return <p className="text-ink-2">Загрузка…</p>
  if (current.isError) return <p className="text-danger" role="alert">Не удалось загрузить контакты.</p>

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (hasErrors && !revoke) {
      setTouched(Object.fromEntries(CHANNELS.map((c) => [c.key, true])))
      return
    }
    if (canSave && !save.isPending) save.mutate()
  }

  return (
    <form onSubmit={submit} className="ocs" noValidate>
      <div className="ocs__head">
        <h1>Контакты</h1>
        <p>
          По этим кнопкам покупатели смогут написать вам с витрины. Для публикации заполните хотя бы один канал связи.
        </p>
      </div>

      {/* Плашка не исчезает при вводе, а меняет тон: иначе форма прыгает
          вверх под курсором ровно в тот момент, когда продавец целится
          в следующее поле. */}
      <div className={`alert ocs__alert ${publication?.published && !detailsChanged && !revoke ? 'alert--info' : 'alert--warn'}`}>
        {filled.length === 0
          ? 'Не заполнено ни одного канала — покупатели не смогут вам написать.'
          : publication?.published && !detailsChanged && !revoke
            ? `Каналов опубликовано: ${filled.length}.`
            : publication?.published
              ? 'Изменения вступят в силу после сохранения.'
              : 'Контакты не опубликованы. Укажите ФИО и подтвердите согласие, чтобы опубликовать их на витрине.'}
      </div>

      <div className="ocs__cols">
        <fieldset className="ocs__form min-w-0" disabled={save.isPending} aria-label="Каналы связи и согласие">
          {CHANNELS.map((c) => {
            const err = touched[c.key] ? errors[c.key] : ''
            return (
              <label key={c.key} className="ocs__field">
                <span>{c.label}</span>
                <input
                  className="ocs__inp"
                  value={contacts[c.key] ?? ''}
                  onChange={(e) => {
                    setDraft({ ...contacts, [c.key]: e.target.value })
                    setConsent(null)
                  }}
                  onBlur={() => setTouched((t) => ({ ...t, [c.key]: true }))}
                  placeholder={c.placeholder}
                  maxLength={200}
                  aria-invalid={err ? true : undefined}
                  aria-describedby={err ? `err-${c.key}` : undefined}
                />
                {err ? (
                  <span className="field__err" id={`err-${c.key}`} role="alert">
                    {err}
                  </span>
                ) : (
                  c.hint && <small>{c.hint}</small>
                )}
              </label>
            )
          })}

          <label className="ocs__field">
            <span>Текст сообщения</span>
            <textarea
              className="ocs__inp"
              rows={3}
              value={messageValue}
              onChange={(e) => setMessage(e.target.value)}
              placeholder="Например: Здравствуйте! Интересует товар с вашей витрины"
              maxLength={200}
            />
            <small>
              Этот текст автоматически подставится в сообщение, когда покупатель перейдёт с витрины по кнопке любого
              мессенджера (кроме VK и Авито).
            </small>
          </label>

          <label className="ocs__field">
            <span>Фамилия, имя, отчество</span>
            <input
              className="ocs__inp"
              autoComplete="name"
              placeholder="Введите ФИО"
              maxLength={200}
              value={name}
              onChange={(e) => {
                setFullName(e.target.value)
                setConsent(null)
              }}
              aria-describedby="contact-name-hint"
            />
            <small id="contact-name-hint">Для публикации контактов. Покупатели не увидят ваше ФИО.</small>
          </label>
          {version ? (
            <div className="ocs__consent">
              <input
                id="contact-consent"
                type="checkbox"
                checked={accepted}
                onChange={(e) => setConsent(e.target.checked)}
                aria-describedby="contact-consent-scope"
              />
              <div id="contact-consent-scope">
                <label htmlFor="contact-consent">Даю согласие на распространение указанных контактов на страницах моей витрины. Условия и запреты не установлены.</label>
                <p className="ocs__lead">Витрина {publication?.shop_url}. Для оформления согласия используется подтверждённая почта{me.data?.email && me.data.email_verified ? ` ${me.data.email}` : ''}.</p>
                <a href="/legal/consent-public" target="_blank" rel="noopener noreferrer">Текст согласия</a>
                {!me.data?.email_verified && <p className="ocs__lead">Для публикации подтвердите почту.</p>}
              </div>
            </div>
          ) : (
            <p className="ocs__lead">Документ согласия пока недоступен.</p>
          )}

          <div className="ocs__contact-actions">
            <button type="submit" className="btn btn--primary btn--pill ocs__save" disabled={!canSave || save.isPending}>
              {save.isPending
                ? publicationAction ? 'Публикую…' : 'Сохраняю…'
                : publicationAction ? 'Опубликовать контакты' : 'Сохранить'}
            </button>
            {save.isError && (
              <p className="hint hint--err" role="alert">
                {errorText(save.error)}
              </p>
            )}
          </div>
        </fieldset>

        <div className="ocs__card ocs__preview">
          <h2>Как увидит покупатель</h2>
          {shown.length === 0 ? (
            <p className="ocs__empty">Кнопки появятся, когда вы заполните хотя бы один канал</p>
          ) : (
            <>
              <div className="ocs__btns">
                {shown.map((c) => (
                  <img key={c.key} src={c.logo} width={40} height={40} alt={c.label} />
                ))}
              </div>
              <p className="ocs__lead">
                Покупатель нажмёт кнопку — откроется чат с вами, а в поле ввода уже будет текст сообщения. В VK текст
                не подставляется, Авито откроет ваш профиль.
              </p>
            </>
          )}
        </div>
      </div>

      {toast && (
        <div className="ocs__toast">
          <Toast text="Изменения сохранены" onClose={() => setToast(false)} />
        </div>
      )}
    </form>
  )
}

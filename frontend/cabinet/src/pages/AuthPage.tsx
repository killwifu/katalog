import { Link, useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { CircleAlert, Gift, Info } from 'lucide-react'
import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { api, ApiError, API_ERRORS, errorText, type RegistrationChoices, type SignupIntent } from '../api'
import { takeFlash } from '../lib/flash'
import { PLAN_NAMES } from '../lib/plans'
import { clearIntent, readIntent } from '../lib/signupIntent'
import { useSingleFlight } from '../lib/singleFlight'
import { AuthHead, AuthShell, EMAIL_RE, Field, SocialLogin, useAuthOptions } from './AuthShell'

// Поля регистрации, к которым возвращает «Изменить почту» на экране
// «Подтвердите почту» (макет 05). Только в памяти вкладки: пароль не пишем
// ни в какое хранилище.
let draft: { email: string; password: string } | null = null
export function setRegistrationDraft(d: { email: string; password: string }) {
  // С экрана «Подтвердите почту» пароль не известен — сохраняем тот, что
  // остался от регистрации в этой вкладке.
  draft = draft && draft.email === d.email && !d.password ? draft : d
}

const LOCK_TEXT = 'Слишком много попыток входа. Попробуйте снова через 15 минут или восстановите пароль.'

export function AuthPage({ mode }: { mode: 'login' | 'register' }) {
  if (mode === 'login') return <LoginPage />
  return new URLSearchParams(location.search).get('oauth_signup') === '1'
    ? <OAuthSignupPage />
    : <RegisterPage />
}

const initialChoices: RegistrationChoices = { offer_accepted: false, mailing_opt_in: false, mailing_data_opt_in: false }

// Макет 04 · «Регистрация».
function RegisterPage() {
  const navigate = useNavigate()
  const [initial] = useState(() => {
    const d = draft
    draft = null
    return d
  })
  const [email, setEmail] = useState(initial?.email ?? '')
  const [password, setPassword] = useState(initial?.password ?? '')
  const [choices, setChoices] = useState(initialChoices)
  const [errors, setErrors] = useState<{ email?: ReactNode; password?: string; offer?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)
  const flight = useSingleFlight()
  // Обычная регистрация (без тарифа в адресе) — на Бесплатном: тариф,
  // запомненный с прошлого визита на лендинг, не подхватываем.
  const [intent] = useState(() => {
    if (!/[?&](plan|trial)=/.test(location.search)) clearIntent()
    return readIntent()
  })

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    // Поля проверяются по нажатию «Создать аккаунт» (заметка макета).
    const next: typeof errors = {}
    if (!EMAIL_RE.test(email.trim())) next.email = 'Проверьте адрес почты — похоже, в нём ошибка'
    if (password.length < 8) next.password = 'Пароль должен быть не короче 8 символов'
    if (!choices.offer_accepted) next.offer = API_ERRORS.offer_required
    setErrors(next)
    if (next.email || next.password || next.offer || !flight.enter()) return
    setBusy(true)
    try {
      await api.register(email.trim(), password, choices, intent)
      setRegistrationDraft({ email: email.trim(), password })
      void navigate({ to: '/check-email' })
    } catch (err) {
      const code = err instanceof ApiError ? err.code : ''
      if (code === 'email_taken') {
        setErrors({
          email: (
            <>
              Эта почта уже зарегистрирована.{' '}
              <Link to="/login" search={{ email: email.trim() }} className="lnk">
                Войти
              </Link>
            </>
          ),
        })
      } else if (code === 'invalid_email') setErrors({ email: 'Проверьте адрес почты — похоже, в нём ошибка' })
      else if (code === 'weak_password' || code === 'password_too_long') setErrors({ password: errorText(err) })
      else if (code === 'offer_required') setErrors({ offer: errorText(err) })
      else setErrors({ form: errorText(err) })
    } finally {
      flight.leave()
      setBusy(false)
    }
  }

  const signUpWith = async (provider: string) => {
    if (!choices.offer_accepted) {
      setErrors({ offer: API_ERRORS.offer_required })
      return
    }
    if (!flight.enter()) return
    setErrors({})
    setBusy(true)
    try {
      const result = await api.startOAuthRegistration(provider, choices, intent)
      location.assign(result.redirect_url)
    } catch (err) {
      setErrors({ form: errorText(err) })
      flight.leave()
      setBusy(false)
    }
  }

  return (
    <AuthShell
      aside={
        <>
          Уже есть аккаунт? <Link to="/login" className="lnk">Войти</Link>
        </>
      }
    >
      <form onSubmit={(e) => void submit(e)} noValidate className="au__form">
        <AuthHead title="Создание аккаунта" lead="Почта и пароль нужны для входа в кабинет" />
        <PlanNote intent={intent} />
        {errors.form && <Alert>{errors.form}</Alert>}
        <div className="au__fields">
          <Field
            label="Почта"
            type="email"
            autoComplete="email"
            placeholder="name@mail.ru"
            value={email}
            error={errors.email}
            onChange={(e) => {
              setEmail(e.target.value)
              setErrors((x) => ({ ...x, email: undefined }))
            }}
          />
          <Field
            label="Пароль"
            type="password"
            autoComplete="new-password"
            placeholder="Не короче 8 символов"
            value={password}
            error={errors.password}
            onChange={(e) => {
              setPassword(e.target.value)
              setErrors((x) => ({ ...x, password: undefined }))
            }}
          />
        </div>
        <RegistrationConsentFields choices={choices} onChange={setChoices} error={choices.offer_accepted ? undefined : errors.offer} disabled={busy} />
        <button type="submit" className="btn btn--primary au-btn" disabled={busy}>
          Создать аккаунт
        </button>
        <SocialLogin intent={intent} disabled={busy} onSignup={(provider) => void signUpWith(provider)} />
        <RegistrationLegalLinks />
      </form>
    </AuthShell>
  )
}

function OAuthSignupPage() {
  const [choices, setChoices] = useState(initialChoices)
  const [offerError, setOfferError] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const flight = useSingleFlight()

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!choices.offer_accepted) {
      setOfferError(true)
      return
    }
    if (!flight.enter()) return
    setError('')
    setBusy(true)
    try {
      const result = await api.completeOAuthRegistration(choices)
      location.assign(result.redirect_url)
    } catch (err) {
      setError(errorText(err))
      flight.leave()
      setBusy(false)
    }
  }

  return (
    <AuthShell aside={<Link to="/login" className="lnk">Вернуться ко входу</Link>}>
      <form onSubmit={(e) => void submit(e)} noValidate className="au__form">
        <AuthHead title="Завершите регистрацию" />
        {error && <Alert>{error}</Alert>}
        <RegistrationConsentFields choices={choices} onChange={setChoices} error={offerError && !choices.offer_accepted ? API_ERRORS.offer_required : undefined} disabled={busy}>
          <RegistrationLegalLinks />
        </RegistrationConsentFields>
        <button type="submit" className="btn btn--primary au-btn" disabled={busy}>Создать аккаунт</button>
      </form>
    </AuthShell>
  )
}

function RegistrationConsentFields({ choices, onChange, error, disabled, children }: {
  choices: RegistrationChoices
  onChange: (choices: RegistrationChoices) => void
  error?: string
  disabled: boolean
  children?: ReactNode
}) {
  return (
    <fieldset className="au-consents" aria-label="Согласия при регистрации" disabled={disabled}>
      <label>
        <input type="checkbox" required checked={choices.offer_accepted}
          aria-invalid={Boolean(error)} aria-describedby={error ? 'signup-offer-error' : undefined}
          onChange={(e) => onChange({ ...choices, offer_accepted: e.currentTarget.checked })} />
        <span>Принимаю условия публичной оферты <small>(обязательно)</small></span>
      </label>
      {error && <p id="signup-offer-error" className="au-msg au-msg--err" role="alert">{error}</p>}
      <label>
        <input type="checkbox" checked={choices.mailing_opt_in}
          onChange={(e) => onChange({ ...choices, mailing_opt_in: e.currentTarget.checked })} />
        <span>Хочу получать рекламные письма ВУАД</span>
      </label>
      <label>
        <input type="checkbox" checked={choices.mailing_data_opt_in}
          onChange={(e) => onChange({ ...choices, mailing_data_opt_in: e.currentTarget.checked })} />
        <span>Согласен на обработку моих данных для рекламной рассылки</span>
      </label>
      {children}
    </fieldset>
  )
}

function RegistrationLegalLinks() {
  return (
    <p className="au-legal">
      <a href="/terms" target="_blank" rel="noopener" className="lnk">Оферта</a>
      {' · '}
      <a href="/privacy" target="_blank" rel="noopener" className="lnk">Политика обработки данных</a>
      {' · '}
      <a href="/legal/consent-mailing" target="_blank" rel="noopener" className="lnk">Документы рассылки</a>
      {' · '}
      <a href="/legal" target="_blank" rel="noopener" className="lnk">Все документы</a>
    </p>
  )
}

// Плашка выбранного тарифа (макет 04 · «Пробный период «Про»» и «Выбран тариф»).
function PlanNote({ intent }: { intent: SignupIntent }) {
  const options = useAuthOptions()
  if (intent.trial) {
    return (
      <div className="au-note">
        <i aria-hidden="true"><Gift size={18} strokeWidth={1.5} /></i>
        <p>
          <b>7 дней тарифа «Про» бесплатно</b>
          <span>Без привязки карты</span>
        </p>
      </div>
    )
  }
  if (!intent.plan) return null
  const year = intent.period === 'year'
  const kop = options.data?.prices[intent.plan]?.[year ? 'year' : 'month']
  const price = kop ? ` — ${(kop / 100).toLocaleString('ru-RU')} ₽ ${year ? 'в год' : 'в месяц'}` : ''
  return (
    <div className="au-note">
      <i aria-hidden="true"><Info size={18} strokeWidth={1.5} /></i>
      <p>
        <b>Тариф «{PLAN_NAMES[intent.plan]}»{price}</b>
        <span>Оплата — после создания витрины</span>
      </p>
    </div>
  )
}

function Alert({ children }: { children: ReactNode }) {
  return (
    <div className="au-alert" role="alert">
      <CircleAlert size={16} strokeWidth={2} aria-hidden="true" />
      <p>{children}</p>
    </div>
  )
}

// Макет 06 · «Вход».
function LoginPage() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const search = new URLSearchParams(location.search)
  const [email, setEmail] = useState(search.get('email') ?? '')
  const [password, setPassword] = useState('')
  const [wrong, setWrong] = useState(false)
  const [locked, setLocked] = useState(false)
  const [error, setError] = useState(search.get('oauth_error') ? 'Не удалось войти через внешний сервис — попробуйте ещё раз' : '')
  const [busy, setBusy] = useState(false)
  const [notice] = useState(() => takeFlash()?.text ?? '')
  const flight = useSingleFlight()

  useEffect(() => {
    if (!locked) return
    const timer = setTimeout(() => setLocked(false), 15 * 60_000)
    return () => clearTimeout(timer)
  }, [locked])

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (locked || !flight.enter()) return
    setError('')
    setWrong(false)
    setBusy(true)
    try {
      const user = await api.login(email.trim(), password)
      queryClient.clear()
      if (!user.email_verified) {
        // Почта не подтверждена — экран 05 (письмо сервер уже отправил).
        void navigate({ to: '/check-email' })
        return
      }
      // Вернуть туда, откуда отправили на вход (см. redirectSearch в main.tsx).
      const back = search.get('redirect')
      if (back && back.startsWith('/') && !back.startsWith('//')) void navigate({ href: back })
      else void navigate({ to: '/' })
    } catch (err) {
      const code = err instanceof ApiError ? err.code : ''
      if (code === 'invalid_credentials') setWrong(true)
      else if (code === 'login_locked') setLocked(true)
      else setError(errorText(err))
    } finally {
      flight.leave()
      setBusy(false)
    }
  }

  return (
    <AuthShell
      aside={
        <>
          Нет аккаунта? <Link to="/register" className="lnk">Создать</Link>
        </>
      }
    >
      <form onSubmit={(e) => void submit(e)} noValidate className="au__form">
        <AuthHead title="Вход в кабинет" />
        {locked && <Alert>{LOCK_TEXT}</Alert>}
        {error && !locked && <Alert>{error}</Alert>}
        {notice && !error && !locked && <p className="au-msg au-msg--ok" role="status">{notice}</p>}
        <div className="au__fields">
          <Field
            label="Почта"
            type="email"
            autoComplete="email"
            placeholder="name@mail.ru"
            value={email}
            invalid={wrong}
            required
            onChange={(e) => {
              setEmail(e.target.value)
              setWrong(false)
              setLocked(false)
            }}
          />
          {/* Одна ошибка на оба поля — чтобы не подсказывать, есть ли такая почта. */}
          <Field
            label="Пароль"
            type="password"
            autoComplete="current-password"
            placeholder="Ваш пароль"
            value={password}
            error={wrong ? 'Неверная почта или пароль' : undefined}
            disabled={locked}
            required
            aside={<Link to="/forgot-password" className="lnk au-field__aside">Забыли пароль?</Link>}
            onChange={(e) => {
              setPassword(e.target.value)
              setWrong(false)
            }}
          />
        </div>
        <button type="submit" className="btn btn--primary au-btn" disabled={busy || locked}>
          Войти
        </button>
        <SocialLogin intent={readIntent()} />
      </form>
    </AuthShell>
  )
}

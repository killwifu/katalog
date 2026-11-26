'use client'

import { saveMetrikaConsent, useMetrikaConsent } from '@/lib/metrikaConsent'
import s from './landing.module.css'

export function CookieBanner() {
  if (useMetrikaConsent() !== null) return null
  return (
    <div className={s.cookie} role="region" aria-label="Уведомление о cookie">
      <p>
        Технические cookie помогают сайту работать. Яндекс Метрика собирает статистику посещений с вашего согласия.
        {' '}<a href="/legal/consent-metrika">Подробнее об обработке данных</a>.
      </p>
      <div className={s.cookieActions}>
        <button type="button" className={s.btn} onClick={() => saveMetrikaConsent('rejected')}>
          Отклонить
        </button>
        <button type="button" className={`${s.btn} ${s.btnPrimary}`} onClick={() => saveMetrikaConsent('accepted')}>
          Принять
        </button>
      </div>
    </div>
  )
}

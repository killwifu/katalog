import type { Metadata } from 'next'
import { ChevronRight } from 'lucide-react'
import layout from '@/components/site/landing.module.css'
import s from '@/components/site/legal.module.css'

export const metadata: Metadata = { title: 'Документы сервиса — вуад' }

const documents = [
  ['/terms', 'Публичная оферта и правила использования сервиса'],
  ['/privacy', 'Политика обработки персональных данных'],
  ['/legal/rightsholders', 'Правообладателям'],
  ['/legal/consent-public', 'Согласие на распространение персональных данных'],
  ['/legal/consent-metrika', 'Согласие на обработку персональных данных для Яндекс Метрики'],
  ['/legal/consent-mailing', 'Рекламная рассылка и согласия'],
]

export default function LegalIndexPage() {
  return (
    <main className={s.page}>
      <div className={layout.in}>
        <h1 className={s.title}>Документы сервиса</h1>
        <ul className={s.list} role="list">
          {documents.map(([href, title]) => (
            <li key={href}>
              <a href={href}>
                {title}
                <ChevronRight size={18} aria-hidden="true" />
              </a>
            </li>
          ))}
        </ul>
      </div>
    </main>
  )
}

import type { Metadata } from 'next'

export const metadata: Metadata = { title: 'Документы сервиса — вуад' }

export default function LegalIndexPage() {
  return (
    <main className="page legal">
      <h1>Документы сервиса</h1>
      <ul>
        <li><a href="/terms">Публичная оферта и правила использования сервиса</a></li>
        <li><a href="/privacy">Политика обработки персональных данных</a></li>
        <li><a href="/legal/rightsholders">Правообладателям</a></li>
        <li><a href="/legal/consent-public">Согласие на распространение персональных данных</a></li>
        <li><a href="/legal/consent-metrika">Согласие на обработку персональных данных для Яндекс Метрики</a></li>
        <li><a href="/legal/consent-mailing">Рекламная рассылка и согласия</a></li>
      </ul>
    </main>
  )
}

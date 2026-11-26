import type { Metadata } from 'next'
import { ComplaintForm } from '@/components/ComplaintForm'

export const metadata: Metadata = { title: 'Жалоба на контент — вуад' }

export default function AbusePage() {
  return (
    <main className="page legal">
      <h1>Жалоба на контент</h1>
      <p>
        Жалобу на витрину, альбом или фото можно отправить через форму ниже.
        Порядок рассмотрения описан в <a href="/terms#section-6">правилах сервиса</a>.
      </p>
      <p>
        Порядок подачи заявления о нарушении исключительных прав и шаблоны опубликованы
        на странице <a href="/legal/rightsholders">«Правообладателям»</a>.
      </p>
      <ComplaintForm />
    </main>
  )
}

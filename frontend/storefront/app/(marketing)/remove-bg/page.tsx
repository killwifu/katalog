import type { Metadata } from 'next'
import { RemoveBgTool } from './RemoveBgTool'
import styles from './remove-bg.module.css'

export const metadata: Metadata = {
  title: 'Убрать фон с фотографии — вуад',
  description: 'Демонстрация инструмента удаления фона. Обработка фотографий пока не подключена.',
}

export default function RemoveBgPage() {
  return (
    <main>
      <section className={styles.top}>
        <div className="wrap">
          <h1>Убрать фон с фотографии</h1>
          <p>Инструмент готовится. Здесь доступен демонстрационный пример. Обработка пока не подключена.</p>
        </div>
      </section>

      <RemoveBgTool />

    </main>
  )
}

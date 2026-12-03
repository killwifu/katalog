import { ReportLink } from './ReportLink'
import styles from './site.module.css'

// Подвал витрины магазина: ссылки на оферту и жалобу должны быть доступны
// с любой страницы с контентом продавца. У лендинга подвал свой (макет 01).
export function SiteFooter() {
  return (
    <footer className={styles.foot}>
      <div className={`wrap ${styles.footIn}`}>
        <span>© 2026 ООО «ЮниверсПлюсТек»</span>
        <a href="/terms">Оферта</a>
        <a href="/terms#section-4">Политика контента</a>
        <a href="/privacy">Персональные данные</a>
        <a href="/legal/rightsholders">Правообладателям</a>
        <a href="/legal">Все документы</a>
        <ReportLink />
      </div>
    </footer>
  )
}

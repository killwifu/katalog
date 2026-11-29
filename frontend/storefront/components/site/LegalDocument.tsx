import layout from './landing.module.css'
import s from './legal.module.css'

const references: Record<string, string> = {
  'support@vuad.ru': 'mailto:support@vuad.ru',
  'uniplustech@mail.ru': 'mailto:uniplustech@mail.ru',
  'vuad.ru/abuse': '/abuse',
  'vuad.ru/legal/privacy': '/privacy',
  'vuad.ru/tariffs': '/pricing',
}

const referencePattern = /(support@vuad\.ru|uniplustech@mail\.ru|vuad\.ru\/(?:abuse|legal\/privacy|tariffs))/g

function linkedText(text: string) {
  return text.split(referencePattern).map((part, index) => (
    index % 2 === 1 ? <a key={index} href={references[part]}>{part}</a> : part
  ))
}

export function LegalDocument({ document, file, editable }: {
  document: { title: string; body: string; revision?: string }
  file: string
  editable?: boolean
}) {
  // Each line is a paragraph or heading. Consecutive bullets form one list.
  const sections = document.body.match(/^(?:• .+(?:\n• .+)*|.+)$/gm) ?? []
  return (
    <main className={s.page}>
      <div className={layout.in}>
        <h1 className={s.title}>{document.title}</h1>
        <div className={s.meta}>
          {document.revision && <span>{document.revision}</span>}
          <nav className={s.files} aria-label="Файлы документа">
            <a href={`/legal-files/${file}.pdf`} download>Скачать PDF</a>
            {editable && <a href={`/legal-files/${file}.docx`} download>Скачать шаблоны Word</a>}
          </nav>
        </div>
        <article className={s.article}>
          {sections.map((section, index) => {
            if (section.startsWith('## ')) {
              const heading = section.slice(3)
              const number = heading.match(/^(\d+)\. /)?.[1]
              return <h2 key={index} id={number ? `section-${number}` : undefined}>{heading}</h2>
            }
            if (section.startsWith('• ')) {
              return <ul key={index}>{section.split('\n').map((item) => (
                <li key={item}>{linkedText(item.slice(2))}</li>
              ))}</ul>
            }
            return <p key={index}>{linkedText(section)}</p>
          })}
        </article>
      </div>
    </main>
  )
}

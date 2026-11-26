import type { Metadata } from 'next'
import { LegalDocument } from '@/components/site/LegalDocument'
import { legalDocuments } from '@/lib/legalDocuments'

const document = legalDocuments['rightsholders']
export const metadata: Metadata = { title: `${document.title} — вуад` }

export default function Page() {
  return <LegalDocument document={document} file="rightsholders" editable />
}

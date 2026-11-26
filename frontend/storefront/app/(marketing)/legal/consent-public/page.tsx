import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { LegalDocument } from '@/components/site/LegalDocument'

export const metadata: Metadata = { title: 'Согласие на распространение персональных данных — вуад' }

export default async function ContactConsentPage() {
  const api = process.env.API_URL ?? 'http://localhost:8080'
  const response = await fetch(`${api}/api/v1/public/legal/consent-public`, { cache: 'no-store' })
  if (response.status === 404) notFound()
  if (!response.ok) throw new Error(`Contact consent document: ${response.status}`)

  const doc: { version: string; text: string } = await response.json()
  const [title, ...paragraphs] = doc.text.trim().split(/\n+/)
  const body = paragraphs.map((paragraph) => /^\d+\. /.test(paragraph) ? `## ${paragraph}` : paragraph).join('\n')

  return <LegalDocument document={{ title, body }} file="consent-public" />
}

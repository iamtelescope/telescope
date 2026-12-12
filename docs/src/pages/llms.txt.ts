import type { APIRoute } from 'astro'
import { grouped, summary, title, url } from '../llms'

export const GET: APIRoute = async ({ site }) => {
    const lines = [`# ${title}`, '', `> ${summary}`, '']
    lines.push(
        `The whole documentation as one file: ${site ? new URL('/llms-full.txt', site).href : '/llms-full.txt'}`,
        '',
    )
    for (const group of await grouped()) {
        lines.push(`## ${group.label}`, '')
        for (const doc of group.docs) {
            const description = doc.data.description ? `: ${doc.data.description}` : ''
            lines.push(`- [${doc.data.title}](${url(doc, site)})${description}`)
        }
        lines.push('')
    }
    return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } })
}

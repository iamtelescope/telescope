import type { APIRoute } from 'astro'
import { grouped, markdown, summary, title, url } from '../llms'

// Everything but the "Optional" section (the changelog and the notes for
// contributors): those are long and are not about how to use Telescope.
export const GET: APIRoute = async ({ site }) => {
    const parts = [`# ${title}`, `> ${summary}`]
    for (const group of await grouped()) {
        if (group.optional) {
            continue
        }
        for (const doc of group.docs) {
            parts.push(`# ${doc.data.title}\n\nSource: ${url(doc, site)}\n\n${markdown(doc)}`)
        }
    }
    return new Response(parts.join('\n\n') + '\n', { headers: { 'Content-Type': 'text/plain; charset=utf-8' } })
}

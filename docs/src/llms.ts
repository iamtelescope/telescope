// The source of /llms.txt and /llms-full.txt: the documentation as plain
// Markdown for a language model. See https://llmstxt.org.
//
// The sections follow the sidebar in astro.config.mjs. A page that fits no
// section goes to "Other", so a new page is never left out.
import { getCollection, type CollectionEntry } from 'astro:content'

import { latest } from './release'

type Doc = CollectionEntry<'docs'>

export const title = 'Telescope'
export const summary =
    'Telescope is a web application to explore logs from ClickHouse, StarRocks, Docker and Kubernetes through one interface. It has a web interface for people, a gRPC API for automation and an MCP server for AI agents. Queries are written in FlyQL.'

const sections: { label: string; optional?: boolean; has: (id: string) => boolean }[] = [
    { label: 'Introduction', has: (id) => id === 'index' },
    { label: 'Setup', has: (id) => id === 'setup' || id.startsWith('setup/') },
    { label: 'API', has: (id) => id === 'api' || id.startsWith('api/') },
    { label: 'MCP', has: (id) => id.startsWith('concepts/mcp-') },
    { label: 'Concepts', has: (id) => id.startsWith('concepts/') },
    { label: 'User interface', has: (id) => id === 'ui' || id.startsWith('ui/') },
    { label: 'How-to guides', has: (id) => id.startsWith('howto/') },
    { label: 'Other', has: (id) => id !== 'changelog' && !id.startsWith('development/') },
    // "Optional" is the name llms.txt gives to what a reader may skip for a
    // shorter context: the history and the notes for contributors.
    { label: 'Optional', optional: true, has: () => true },
]

export async function grouped(): Promise<{ label: string; optional: boolean; docs: Doc[] }[]> {
    const docs = (await getCollection('docs')).filter((doc) => !doc.data.draft)
    docs.sort((a, b) => a.id.localeCompare(b.id))
    const groups = sections.map((s) => ({ label: s.label, optional: s.optional === true, docs: [] as Doc[] }))
    for (const doc of docs) {
        groups[sections.findIndex((s) => s.has(doc.id))].docs.push(doc)
    }
    return groups.filter((g) => g.docs.length > 0)
}

export function url(doc: Doc, site: URL | undefined): string {
    const path = doc.id === 'index' ? '/' : `/${doc.id}/`
    return site ? new URL(path, site).href : path
}

// The body of a page as plain Markdown, for llms.txt and llms-full.txt: the
// files a language model reads in place of the site.
//
// It drops what only the site needs: MDX imports and the raw HTML blocks of
// the layout (a style sheet, a hero heading, a wrapper, a picture pair).
//
// This is not a sanitizer and must not be read as one. The input is the pages
// of this repository, at build time; the output is a text file that no browser
// renders as HTML. A block that the pattern misses leaves some markup in that
// text file and nothing else, so one pass is enough.
export function markdown(doc: Doc): string {
    return (doc.body ?? '')
        .replace(/^import .*$/gm, '')
        .replace(/\{latest\.(version|date)\}/g, (_, key: 'version' | 'date') => latest[key])
        .replace(/<(style|h1|div|picture)[\s\S]*?<\/\1>/g, '')
        .replace(/\n{3,}/g, '\n\n')
        .trim()
}

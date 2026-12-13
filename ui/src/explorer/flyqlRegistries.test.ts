import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

import { parse as parseColumns } from 'flyql/columns'
import { describe, expect, it } from 'vitest'

import { applyColumnPipeline, rendererRegistry, transformerRegistry } from './flyqlRegistries'

/*
 * The browser half of the shared transformer cases. The server runs the same
 * files against its Go copy of the transformers
 * (server/internal/domain/datasources/transformers), so the explorer and the
 * API agree on what a column expression means.
 */

const testDataDir = fileURLToPath(new URL('../../../tests-data/transformers/', import.meta.url))

function loadFixture<T>(name: string): T {
    return JSON.parse(readFileSync(testDataDir + name, 'utf-8')) as T
}

interface ArgSignature {
    type: string
    required: boolean
}

interface Signature {
    name: string
    input_type: string
    output_type: string
    args: ArgSignature[]
}

interface ApplyCase {
    name: string
    column: string
    value: unknown
    expected: unknown
    only?: 'server' | 'ui'
}

interface RegisteredTransformer {
    name: string
    inputType: string
    outputType: string
    argSchema?: { type: string; required: boolean }[]
}

describe('transformer_signatures', () => {
    const { transformers } = loadFixture<{ transformers: Signature[] }>('signatures.json')
    const registry = transformerRegistry as unknown as {
        names(): string[]
        get(name: string): RegisteredTransformer | null
    }

    it('registers exactly the listed transformers', () => {
        expect([...registry.names()].sort()).toEqual(transformers.map((t) => t.name).sort())
    })

    for (const want of transformers) {
        it(want.name, () => {
            const t = registry.get(want.name)
            expect(t).not.toBeNull()
            expect({
                name: t!.name,
                input_type: t!.inputType,
                output_type: t!.outputType,
                args: (t!.argSchema ?? []).map((a) => ({ type: a.type, required: a.required })),
            }).toEqual(want)
        })
    }
})

describe('transformer_apply', () => {
    const { tests } = loadFixture<{ tests: ApplyCase[] }>('apply.json')

    for (const c of tests.filter((t) => t.only === undefined || t.only === 'ui')) {
        it(c.name, () => {
            const columns = parseColumns(c.column, { transformers: true, renderers: true })
            expect(columns).toHaveLength(1)
            const column = columns[0] as unknown as Parameters<typeof applyColumnPipeline>[0]
            expect(applyColumnPipeline(column, c.value).value).toEqual(c.expected)
        })
    }
})

describe('renderer_signatures', () => {
    const { max_per_column: maxPerColumn, renderers } = JSON.parse(
        readFileSync(fileURLToPath(new URL('../../../tests-data/renderers/signatures.json', import.meta.url)), 'utf-8'),
    ) as { max_per_column: number; renderers: { name: string; args: ArgSignature[] }[] }
    const registry = rendererRegistry as unknown as {
        names(): string[]
        get(name: string): { name: string; argSchema?: ArgSignature[] } | null
        getDiagnose(): ((column: unknown) => unknown[]) | null
    }

    it('registers exactly the listed renderers', () => {
        expect([...registry.names()].sort()).toEqual(renderers.map((r) => r.name).sort())
    })

    for (const want of renderers) {
        it(want.name, () => {
            const r = registry.get(want.name)
            expect(r).not.toBeNull()
            expect({
                name: r!.name,
                args: (r!.argSchema ?? []).map((a) => ({ type: a.type, required: a.required })),
            }).toEqual(want)
        })
    }

    it(`allows at most ${maxPerColumn} renderer per column`, () => {
        const diagnose = registry.getDiagnose()!
        const names = renderers.map((r) => ({ name: r.name, arguments: [] }))
        expect(diagnose({ renderers: names.slice(0, maxPerColumn) })).toEqual([])
        expect(diagnose({ renderers: names.slice(0, maxPerColumn + 1) })).toHaveLength(1)
    })
})

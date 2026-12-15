import { useMemo, useState } from 'react'
import Editor, { loader, type Monaco } from '@monaco-editor/react'
import type { editor } from 'monaco-editor'
/*
 * Deliberately the editor API entry point rather than the `monaco-editor`
 * barrel: the barrel pulls in EVERY language service and its web worker
 * (TypeScript alone is a 6.6MB chunk) plus all locales, none of which a SQL
 * WHERE box needs. Importing the API and just the SQL grammar keeps the build
 * to what is actually used — which matters because `dist/` gets embedded in
 * the Go binary.
 *
 * The paths omit `esm/vs/`: monaco's exports map is `"./*": "./esm/vs/*.js"`,
 * so including it resolves to `esm/vs/esm/vs/...` and fails. The SQL grammar
 * moved to `languages/definitions/` in 0.56 — the older
 * `basic-languages/sql/sql.contribution` path no longer exists.
 */
import * as monaco from 'monaco-editor/editor/editor.api'
import 'monaco-editor/languages/definitions/sql/register'
// editor.api ships no editor contributions, so each behaviour this editor
// actually uses is registered explicitly: the placeholder hint, and the bracket
// matching that EDITOR_OPTIONS asks for below. Everything else Monaco can do —
// find, folding, suggestions, code actions — is deliberately absent.
import 'monaco-editor/features/placeholderText/register'
import 'monaco-editor/features/bracketMatching/register'
import EditorWorker from 'monaco-editor/editor/editor.worker?worker'

import type { Source } from '@/api/sources'
import { useThemeControl } from '@/app/theme'
import styles from './RawQueryEditor.module.css'

/**
 * Monaco resolves its worker through this global. Only the base editor worker
 * is registered because no language services are loaded — SQL highlighting is
 * a Monarch grammar that runs on the main thread.
 */
self.MonacoEnvironment = {
    getWorker: () => new EditorWorker(),
}

/**
 * Use the bundled Monaco rather than the CDN copy `@monaco-editor/react`
 * fetches by default — Telescope is frequently run on networks with no route
 * to jsdelivr, and a self-hosted binary should not depend on one.
 *
 * This module is imported lazily (see ExplorerControls) precisely because it
 * pulls Monaco in; nothing here runs unless raw query mode is switched on.
 */
loader.config({ monaco })

const EDITOR_OPTIONS: editor.IStandaloneEditorConstructionOptions = {
    readOnly: false,
    fontSize: 13,
    padding: { top: 20, bottom: 6 },
    contextmenu: false,
    tabCompletion: 'on',
    overviewRulerLanes: 0,
    lineNumbersMinChars: 0,
    scrollBeyondLastLine: false,
    scrollbar: {
        horizontal: 'hidden',
        vertical: 'hidden',
        alwaysConsumeMouseWheel: false,
        useShadows: false,
    },
    occurrencesHighlight: 'off',
    find: {
        addExtraSpaceOnTop: false,
        autoFindInSelection: 'never',
        seedSearchStringFromSelection: 'never',
    },
    wordBasedSuggestions: 'off',
    lineDecorationsWidth: 0,
    hideCursorInOverviewRuler: true,
    glyphMargin: false,
    scrollBeyondLastColumn: 0,
    automaticLayout: true,
    minimap: { enabled: false },
    folding: false,
    lineNumbers: 'off',
    renderLineHighlight: 'none',
    matchBrackets: 'always',
}

// The frame paints the background, the same one the FlyQL editors have; Monaco's
// own (#1e1e1e in vs-dark) would sit on top of it as a different shade.
const TRANSPARENT = {
    'editor.background': '#00000000',
    'editorGutter.background': '#00000000',
}

function defineThemes(instance: Monaco) {
    instance.editor.defineTheme('telescope', {
        base: 'vs',
        inherit: true,
        colors: { ...TRANSPARENT, 'editorGhostText.foreground': '#c6c6c6' },
        rules: [
            { token: 'identifier', foreground: '0451a5' },
            { token: 'string.sql', foreground: '8b0000' },
            { token: 'operator.sql', foreground: '0089ab' },
        ],
    })
    instance.editor.defineTheme('telescope-dark', {
        base: 'vs-dark',
        inherit: true,
        colors: { ...TRANSPARENT, 'editorGhostText.foreground': '#676767' },
        rules: [
            { token: 'identifier', foreground: '6e9fff' },
            { token: 'string.sql', foreground: 'ce9178' },
            { token: 'operator.sql', foreground: '0089ab' },
        ],
    })
}

function rawQueryExample(source: Source): string {
    if (source.kind !== 'clickhouse' && source.kind !== 'starrocks') {
        return ''
    }
    const columns: string[] = []
    for (const [name, column] of Object.entries(source.columns ?? {})) {
        if (column.type.toLowerCase().includes('string') && columns.length < 4) {
            columns.push(name)
        }
    }
    if (columns.length === 1) {
        return `${columns[0]} = 'value'`
    }
    if (columns.length === 2 || columns.length === 3) {
        return `${columns[0]} = 'value' AND ${columns[1]} != 'value'`
    }
    if (columns.length === 4) {
        return `${columns[0]} LIKE '%value%' AND ${columns[1]} != 'value' OR match(${columns[2]}, 'rege[xX]$') AND NOT match(${columns[3]}, 'reg ex$')`
    }
    return ''
}

interface RawQueryEditorProps {
    source: Source
    value: string
    onChange: (value: string) => void
    onSubmit: () => void
}

export default function RawQueryEditor({ source, value, onChange, onSubmit }: RawQueryEditorProps) {
    const { theme } = useThemeControl()
    const [focused, setFocused] = useState(false)

    const placeholder = useMemo(() => rawQueryExample(source), [source])

    // Grows with the content instead of scrolling inside a fixed box: a WHERE
    // clause is usually one line, and the editor should not reserve more.
    const height = 24 + ((value.match(/\n/g) ?? []).length + 1) * 20

    const onMount = (instance: editor.IStandaloneCodeEditor, monacoInstance: Monaco) => {
        instance.updateOptions({ placeholder })
        instance.addAction({
            id: 'submit',
            label: 'Run query',
            keybindings: [
                monacoInstance.KeyMod.CtrlCmd | monacoInstance.KeyCode.Enter,
                monacoInstance.KeyMod.Shift | monacoInstance.KeyCode.Enter,
            ],
            run: () => onSubmit(),
        })
        // Monaco's own find widget would otherwise swallow Cmd+F inside the bar.
        monacoInstance.editor.addKeybindingRule({
            keybinding: monacoInstance.KeyMod.CtrlCmd | monacoInstance.KeyCode.KeyF,
            command: null,
        })
        instance.onDidFocusEditorWidget(() => setFocused(true))
        instance.onDidBlurEditorWidget(() => setFocused(false))
    }

    return (
        <div
            className={focused ? `${styles.editor} ${styles.focused}` : styles.editor}
            style={{ height }}
            data-qa="raw-query-editor"
        >
            <span className={styles.label}>RAW query (SQL WHERE statement)</span>
            <Editor
                value={value}
                onChange={(next) => onChange(next ?? '')}
                language="sql"
                theme={theme === 'dark' ? 'telescope-dark' : 'telescope'}
                options={EDITOR_OPTIONS}
                beforeMount={defineThemes}
                onMount={onMount}
            />
        </div>
    )
}

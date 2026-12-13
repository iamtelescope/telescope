import { fileURLToPath, URL } from 'node:url'

import { defineConfig } from 'vitest/config'

/*
 * Its own file rather than a `test` block in vite.config.ts.
 *
 * Vitest's config type and Vite 8's plugin types disagree about the bundler's
 * plugin context -- rolldown against rollup -- so a merged config typechecks
 * only by loosening one of them. Keeping them apart costs one duplicated alias
 * and keeps both honest.
 *
 * No plugins and no environment: everything tested here is pure. These are the
 * parsers and formatters the explorer's state rides on, and they need neither
 * React nor a DOM -- jsdom would be a large dependency bought for nothing.
 */
export default defineConfig({
    resolve: {
        alias: {
            '@': fileURLToPath(new URL('./src', import.meta.url)),
        },
    },
    test: {
        include: ['src/**/*.test.ts'],
    },
})

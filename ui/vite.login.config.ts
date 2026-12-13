import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

/**
 * Builds the login page renderer, which prerenders Gravity components to static
 * HTML for the Go auth templates. Separate from the app build: this produces a
 * Node script, not a browser bundle, and nothing it emits ships to users — only
 * the HTML it writes does.
 *
 * `noExternal` on the Gravity packages is required because they import CSS,
 * which Node's loader cannot resolve on its own; routing them through Vite lets
 * those imports be handled and discarded.
 */
export default defineConfig({
    plugins: [react()],
    build: {
        ssr: 'src/login/render.tsx',
        outDir: 'login-dist',
        emptyOutDir: true,
        // Gravity's COMPONENT styles live in per-component CSS files pulled in
        // by the JS imports -- `styles/styles.css` carries only tokens and base
        // rules. An SSR build discards CSS by default (there is no HTML entry to
        // attach it to), which would ship a page with unstyled inputs and
        // buttons. Emitting it lets the renderer inline exactly the components
        // this page actually imports.
        ssrEmitAssets: true,
        rollupOptions: { output: { entryFileNames: 'render.mjs', assetFileNames: 'components.css' } },
    },
    ssr: { noExternal: ['@gravity-ui/uikit', '@gravity-ui/icons'] },
})

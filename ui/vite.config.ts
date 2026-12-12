import { fileURLToPath, URL } from 'node:url'

import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const backendUrl = process.env.VITE_BACKEND_URL || 'http://127.0.0.1:9899'
const port = Number(process.env.VITE_UI_PORT || 5174)

// Everything the Go server owns is proxied so the browser sees a single origin:
// the session and csrftoken cookies are then sent on every request without any
// CORS or SameSite juggling.
//
// changeOrigin stays false so the upstream keeps seeing the dev origin in the
// Host header -- the Go server builds absolute redirect URLs from it, and any
// Origin/Referer check must resolve back to where the browser actually is.
// (It is NOT about cookie transmission: the browser decides which cookies to
// send from the request URL, not from the upstream Host header.)
//
// These are prefix matches, so anchor anything that could shadow a client
// route. /user is an exact-match regex because a future /users page would
// otherwise never reach React Router.
const proxied: (string | RegExp)[] = [
    '/ui/v1',
    '/logout',
    '/signup',
    // The login page is server-rendered and loads its stylesheet from
    // /auth/assets; without this the dev server answers with index.html and the
    // login form renders unstyled.
    '/auth/assets',
    /^\/login(\/|$)/,
    /^\/user$/,
    // The OAuth server's own endpoints. /oauth/consent is NOT here: that one
    // is a page of this app.
    /^\/oauth\/(authorize|token|revoke)$/,
    '/.well-known',
]

export default defineConfig({
    server: {
        port,
        strictPort: true,
        proxy: Object.fromEntries(
            proxied.map((path) => [
                path instanceof RegExp ? path.source : path,
                { target: backendUrl, changeOrigin: false },
            ]),
        ),
    },
    // Emits the bundle's own <script>/<link> as './static/...' rather than
    // '/static/...'. That is what makes ONE prebuilt bundle runnable at any
    // subpath: the Go server injects <base href="/prefix/"> at serve time and
    // the browser resolves these relative URLs through it. An absolute '/static'
    // would ignore <base> and 404 behind a reverse proxy.
    //
    // Safe at the root too: <base href="/"> is what the browser assumes anyway.
    base: './',
    build: {
        // The Go server serves the embedded bundle's assets from /static
        // (internal/web/ui/handler.go: staticPrefix), so the build has to put
        // them there.
        assetsDir: 'static',
    },
    plugins: [
        react(),
        // The Go server injects <base href> into index.html; the dev server
        // does not. Without it a relative URL in index.html -- the favicons --
        // resolves against the current route: on /rbac/users, ./favicon.svg is
        // /rbac/favicon.svg, which is index.html, and the browser falls back to
        // whatever /favicon.ico it has cached. Dev only: the built bundle must
        // stay free of it, or the server's own <base> would be the second one.
        {
            name: 'telescope-dev-base',
            apply: 'serve',
            transformIndexHtml: () => [{ tag: 'base', attrs: { href: '/' }, injectTo: 'head-prepend' }],
        },
    ],
    resolve: {
        alias: {
            '@': fileURLToPath(new URL('./src', import.meta.url)),
        },
    },
})

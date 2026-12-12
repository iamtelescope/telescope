import { copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { renderToStaticMarkup } from 'react-dom/server'

import type { ReactElement } from 'react'

import { LAYOUT_CSS } from './layout'
import { LoginPage } from './LoginPage'
import { LogoutPage } from './LogoutPage'
import { SetPasswordPage } from './SetPasswordPage'
import { SignupDisabledPage } from './SignupDisabledPage'
import { SignupPage } from './SignupPage'
import { T, SUBSTITUTIONS } from './tokens'

// Anchored to the working directory rather than the bundle's own location:
// this file is built to login-dist/, at a different depth from its source, so
// import.meta-relative paths would silently mean different things before and
// after bundling. The Makefile target runs from ui/.
const ROOT = process.cwd()
const GRAVITY_CSS = `${ROOT}/node_modules/@gravity-ui/uikit/styles/styles.css`
// Emitted alongside this script by the SSR build (see vite.login.config.ts):
// the per-component styles for exactly the components imported here.
const COMPONENT_CSS = `${ROOT}/login-dist/components.css`
const APP_CSS = `${ROOT}/src/index.css`

/*
 * The faces these pages use, copied out of node_modules and served by the Go
 * binary next to the wordmark icon. Self-hosted rather than fetched from
 * Google: a Telescope behind a firewall would otherwise render the sign-in
 * page in a fallback face, and every sign-in would announce the installation
 * to a third party.
 */
const FONTS = [
    {
        family: 'Open Sans Variable',
        weight: '300 800',
        file: 'open-sans-latin-wght-normal.woff2',
        from: `${ROOT}/node_modules/@fontsource-variable/open-sans/files/open-sans-latin-wght-normal.woff2`,
    },
    {
        family: 'Chakra Petch',
        weight: '600',
        file: 'chakra-petch-latin-600-normal.woff2',
        from: `${ROOT}/node_modules/@fontsource/chakra-petch/files/chakra-petch-latin-600-normal.woff2`,
    },
]

const FONT_DIR = `${ROOT}/../server/internal/auth/assets/fonts`

function fontFaceCss(): string {
    mkdirSync(FONT_DIR, { recursive: true })
    return FONTS.map((font) => {
        if (!existsSync(font.from)) {
            throw new Error(`login: ${font.from} not found -- run npm install in ui/`)
        }
        copyFileSync(font.from, `${FONT_DIR}/${font.file}`)
        return [
            '@font-face {',
            `  font-family: '${font.family}';`,
            '  font-style: normal;',
            '  font-display: swap;',
            `  font-weight: ${font.weight};`,
            `  src: url("${T.base}/auth/assets/fonts/${font.file}") format('woff2');`,
            '}',
        ].join('\n')
    }).join('\n')
}

for (const required of [GRAVITY_CSS, `${ROOT}/../server/internal/auth/templates`]) {
    if (!existsSync(required)) {
        throw new Error(`login: ${required} not found — run this from the ui directory`)
    }
}

/**
 * The app's brand palette, taken from its own stylesheet between the marker
 * comments so the two cannot drift. Only that section is lifted: the rest of
 * index.css styles the app shell and the FlyQL editors, neither of which exists
 * on this page.
 */
function brandTokens(css: string): string {
    const start = css.indexOf('/* BRAND-TOKENS-START')
    const end = css.indexOf('/* BRAND-TOKENS-END */')
    if (start === -1 || end === -1) {
        throw new Error('login: BRAND-TOKENS markers missing from src/index.css')
    }
    return css.slice(start, end).trim()
}

const gravityCss = readFileSync(GRAVITY_CSS, 'utf8')
const componentCss = readFileSync(COMPONENT_CSS, 'utf8')
const appCss = readFileSync(APP_CSS, 'utf8')
const brandCss = brandTokens(appCss)

/** Every auth page generated from these components, and where each lands. */
const PAGES: { file: string; element: ReactElement }[] = [
    { file: 'login.html', element: <LoginPage /> },
    { file: 'logout.html', element: <LogoutPage /> },
    { file: 'signup.html', element: <SignupPage /> },
    { file: 'signup_disabled.html', element: <SignupDisabledPage /> },
    { file: 'set_password.html', element: <SetPasswordPage /> },
]

const styles = [
    // Chakra Petch is the wordmark's own face, not the body's -- see
    // src/main.tsx and AppShell.module.css for the app shell's copy of these
    // same faces, and layout.ts's .login-wordmark-text for where it lands.
    fontFaceCss(),
    gravityCss,
    componentCss,
    brandCss,
    LAYOUT_CSS,
].join('\n')

for (const { file, element } of PAGES) {
    // React hoists a `<link rel="preload" as="image">` for every <img> to the
    // top of the markup. For the provider icons that is outside the template
    // loop and condition the image belongs to, where its action has no value
    // and the template fails. The buttons are on screen at once, so the hint
    // buys nothing; drop it.
    const markup = renderToStaticMarkup(element).replace(
        /<link rel="preload" as="image" href="AT_(?:GITHUB|OIDC)_ICON_AT"\/>/g,
        '',
    )

    const page = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>Telescope</title>
    <link rel="icon" href="${T.base}/auth/assets/favicon.svg" type="image/svg+xml">
    <link rel="icon" href="${T.base}/auth/assets/favicon-32.png" type="image/png" sizes="32x32">
    <link rel="icon" href="${T.base}/auth/assets/favicon.ico" sizes="any">
    <!-- GENERATED by ui/src/login — do not edit. Run \`make login-template\`. -->
    <style>
${styles}
    </style>
  </head>
  <body class="g-root g-root_theme_dark">
${markup}
  </body>
</html>
`

    // Substituted over the whole page, not just the markup: the @font-face
    // rules in the style block carry the base-path token too.
    let html = page
    for (const [token, action] of Object.entries(SUBSTITUTIONS)) {
        html = html.replaceAll(token, action)
    }

    // A surviving token means a placeholder was rendered with no substitution,
    // and users would be shown literal `AT_..._AT` text.
    const orphan = html.match(/AT_[A-Z_]+_AT/)
    if (orphan) {
        throw new Error(`login: unsubstituted token ${orphan[0]} in ${file}`)
    }

    const out = `${ROOT}/../server/internal/auth/templates/${file}`
    writeFileSync(out, html)
    console.log(`auth templates: wrote ${file} (${Math.round(html.length / 1024)} KB)`)
}

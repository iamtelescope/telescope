/**
 * Page layout for the prerendered login template.
 *
 * A plain string rather than a CSS Module: this bundle is built for SSR, where
 * Vite emits module CSS to a separate asset with hashed class names and no HTML
 * entry to attach it to. Keeping the handful of rules here means the renderer
 * has everything it needs in one place.
 *
 * Every value is a Gravity token, so the page inherits the app's palette in
 * both themes rather than carrying its own colours.
 */
export const LAYOUT_CSS = `
/*
 * The app's reset, restated: index.css declares it below the BRAND-TOKENS
 * markers, so the generator does not inline it. Without it, padding widens
 * every box -- the card came out 466px against a max-width of 400px.
 */
*,
*::before,
*::after {
  box-sizing: border-box;
}

/*
 * The user agent gives <body> an 8px margin and a white background, both of
 * which showed as a pale border around the page -- most obvious in dark mode,
 * and along the scrollbar gutter.
 *
 * The background has to be repeated here rather than left to .login-page:
 * Gravity declares its variables on .g-root, which is a div INSIDE body, so
 * body cannot see the token. The generated shell therefore carries the theme
 * classes on <body> itself, which is what puts --g-color-base-background in
 * scope for this rule.
 *
 * color-scheme makes the scrollbar and form controls follow suit instead of
 * staying light on a dark page.
 */
html,
body {
  margin: 0;
  min-height: 100%;
}

/*
 * The dark theme's own page colour, flat. This used to be a diagonal wash of
 * brand-950, and a full viewport of a saturated teal reads far greener than the
 * same colour does in a 200px column -- the page arrived somewhere the app
 * never goes. Sitting on surface-900 puts the sign-in page on exactly the
 * ground the app opens onto.
 *
 * Set on <body> rather than <html> deliberately: the surface tokens are
 * declared on .g-root, which IS body, so html cannot resolve them. A background
 * on body propagates to the canvas when html has none, so this still fills the
 * viewport and the overscroll area.
 *
 * The selector must carry .g-root: Gravity sets a background on that same class,
 * on this very element, and a bare body selector loses to it on specificity no
 * matter where it sits in the file.
 *
 * The same in both themes, like the sidebar, which does not follow the theme
 * either -- only the card does.
 */
body.g-root {
  background: var(--telescope-surface-900);
}
/*
 * Dark regardless of the OS setting: the page is the dark theme's surface
 * carrying a dark card in both themes, so the scrollbar and any form-control
 * chrome the browser draws itself have to match that, not the reader's
 * preference.
 */
body {
  color-scheme: dark;
}

/*
 * The card, which is the only thing on the page now that the background is the
 * app's own surface. It does not follow the OS theme: page and card are both
 * dark whatever the reader prefers.
 */
:root {
  /* AuthLayout scopes the card to theme_dark, so its text and controls are
     light whatever the OS is set to.

     The raised surface the app uses for its own chrome (surface-700), at half
     strength so the page still reads through: this should sit ON the
     background as a lifted panel, the way a card does inside the app. The
     border stays light so the edge still catches. */
  --login-card-bg: rgba(54, 63, 63, 0.55);
  --login-card-border: rgba(255, 255, 255, 0.16);
  --login-card-shadow: 0 8px 32px rgba(0, 0, 0, 0.35);
  /* Controls sit ON the glass, so they cannot keep an opaque fill or they
     read as solid panels punched through it. A light wash rather than a dark
     one: against dark glass, lifting the inputs reads better than sinking
     them. */
  --login-control-bg: rgba(255, 255, 255, 0.08);
}

/*
 * ThemeProvider's scoped wrapper carries .g-root too, and Gravity paints that
 * class with the flat theme background -- which sits directly over the body
 * gradient and hides it. Only body should paint here.
 *
 * Same specificity as .g-root, so this relies on being emitted after it, which
 * the generator guarantees: the layout CSS is appended last.
 */
.login-root {
  background: transparent;
}

.login-page {
  min-height: 100vh;
  padding: var(--g-spacing-6);
  background: transparent;
}
/*
 * Centred with auto margins rather than the parent's justify-content: when the
 * card is taller than the viewport, centring from the flex container pushes its
 * top out of reach and the overflow cannot be scrolled back to. Auto margins
 * collapse to the padding instead, so a short window scrolls cleanly.
 */
.login-card {
  margin: auto;
  display: flex;
  flex-direction: column;
  width: 100%;
  max-width: 400px;
  padding: var(--g-spacing-8);
  gap: var(--g-spacing-5);
  border: 1px solid var(--login-card-border);
  border-radius: var(--g-border-radius-xl);
  background: var(--login-card-bg);
  box-shadow: var(--login-card-shadow);
  /* The frosting itself. Chrome and Safari both need it; where it is
     unsupported the card simply stays translucent, which still reads. */
  backdrop-filter: blur(16px) saturate(140%);
  -webkit-backdrop-filter: blur(16px) saturate(140%);
}

/* Gravity's inputs ship an opaque fill, which looks like a solid card sitting
   on the glass rather than part of it. */
.login-card .g-text-input__control {
  background: var(--login-control-bg);
}
/*
 * Icon + live text, not a flat image -- see AuthLayout's comment. Sizing and
 * type treatment copied from the app's own sidebar wordmark
 * (ui/src/app/AppShell.module.css): 29px icon, Chakra Petch at weight 600,
 * uppercase with tracking so the caps do not close up on each other, colour
 * left to the theme-neutral primary-text token (white here, since this page
 * is pinned to dark) rather than a one-off.
 */
.login-wordmark {
  display: flex;
  align-items: center;
  gap: 8px;
  align-self: flex-start;
}
/* The cells fill about 72% of the file's box: 40px here shows a 29px mark. */
.login-wordmark-icon {
  display: block;
  height: 40px;
  width: 40px;
}
.login-wordmark-text {
  font-family: 'Chakra Petch', var(--g-font-family-sans);
  font-size: 19px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--g-color-text-primary);
}
.login-form {
  display: flex;
  flex-direction: column;
  gap: var(--g-spacing-4);
}
.login-field {
  display: flex;
  flex-direction: column;
  gap: var(--g-spacing-1);
}
.login-sso {
  display: block;
}
.login-sso-icon {
  width: 16px;
  height: 16px;
  object-fit: contain;
}
.login-error-details {
  color: var(--g-color-text-secondary);
  font-size: var(--g-text-body-1-font-size);
}
.login-error-details summary {
  cursor: pointer;
}
.login-error-details pre {
  margin: var(--g-spacing-2) 0 0;
  padding: var(--g-spacing-2) var(--g-spacing-3);
  border-radius: var(--g-border-radius-m);
  background: var(--g-color-base-generic);
  color: var(--g-color-text-primary);
  font-family: var(--g-font-family-monospace);
  font-size: var(--g-text-code-1-font-size);
  white-space: pre-wrap;
  word-break: break-all;
  user-select: all;
}
`

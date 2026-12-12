/**
 * Placeholders standing in for Go template actions during the React render.
 *
 * They are plain ASCII with no HTML-special characters, so React cannot mangle
 * them wherever they land — text node, attribute value, anywhere. Writing the
 * actions directly would break: React escapes `"` in text nodes, turning
 * `{{ if eq .ForceAuthProvider "github" }}` into `... &quot;github&quot;`,
 * which `html/template` then refuses to parse.
 *
 * `render.tsx` swaps them for real actions after rendering.
 */
export const T = {
    /**
     * The URL prefix Telescope is served under, "" at the root. Every
     * server-relative URL on these pages has to carry it: the proxy strips the
     * prefix before the Go router sees the request, so nothing else can add it
     * back on the way out.
     */
    base: 'AT_BASE_AT',
    csrf: 'AT_CSRF_AT',
    next: 'AT_NEXT_AT',
    username: 'AT_USERNAME_AT',
    code: 'AT_CODE_AT',
    error: 'AT_ERROR_AT',
    ifError: 'AT_IF_ERROR_AT',
    /** The lines a reader hands to an administrator: code, provider, status, time, request id. */
    errorDetails: 'AT_ERROR_DETAILS_AT',
    ifErrorDetails: 'AT_IF_ERROR_DETAILS_AT',
    githubIcon: 'AT_GITHUB_ICON_AT',
    ifCode: 'AT_IF_CODE_AT',
    elseNoCode: 'AT_ELSE_NO_CODE_AT',
    ifGithub: 'AT_IF_GITHUB_AT',
    /** Opens the loop over the OIDC providers of the config; `end` closes it. */
    eachOidc: 'AT_EACH_OIDC_AT',
    /** Inside the loop the dot is one provider, so the root needs `$`. */
    rootBase: 'AT_ROOT_BASE_AT',
    oidcSlug: 'AT_OIDC_SLUG_AT',
    /** A built-in mark under /auth/assets/providers, or the image of the config as a data: URL. */
    oidcIcon: 'AT_OIDC_ICON_AT',
    /** The whole text of the button: `button_text`, or "Sign in with <name>". */
    oidcButton: 'AT_OIDC_BUTTON_AT',
    ifForceGithub: 'AT_IF_FORCE_GITHUB_AT',
    ifForceOidc: 'AT_IF_FORCE_OIDC_AT',
    end: 'AT_END_AT',
} as const

/** Applied longest-key-first so no token is a prefix of another's match. */
export const SUBSTITUTIONS: Record<string, string> = {
    [T.base]: '{{ .BasePath }}',
    [T.csrf]: '{{ .CSRFToken }}',
    [T.next]: '{{ .Next }}',
    [T.username]: '{{ .Username }}',
    [T.code]: '{{ .Code }}',
    [T.error]: '{{ .Error }}',
    [T.ifError]: '{{ if .Error }}',
    [T.errorDetails]: '{{ .ErrorDetails }}',
    [T.ifErrorDetails]: '{{ if .ErrorDetails }}',
    [T.githubIcon]: '{{ .GitHubIconURL }}',
    [T.ifCode]: '{{ if .Code }}',
    [T.elseNoCode]: '{{ else }}',
    [T.ifGithub]: '{{ if .GitHubEnabled }}',
    [T.eachOidc]: '{{ range .OIDCProviders }}',
    [T.rootBase]: '{{ $.BasePath }}',
    [T.oidcSlug]: '{{ .Slug }}',
    [T.oidcIcon]: '{{ .IconURL }}',
    [T.oidcButton]: '{{ .ButtonText }}',
    [T.ifForceGithub]: '{{ if eq .ForceAuthProvider "github" }}',
    [T.ifForceOidc]: '{{ if .Forced }}',
    [T.end]: '{{ end }}',
}

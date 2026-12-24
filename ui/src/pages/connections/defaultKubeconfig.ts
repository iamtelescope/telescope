/** The first allowed path that names one file: the server config lists masks, and a mask is not a path. */
export function defaultKubeconfigPath(allowedPaths: readonly string[]): string | undefined {
    return allowedPaths.find((path) => !/[*?[\\]/.test(path))
}

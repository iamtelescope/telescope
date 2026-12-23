/**
 * A change the server refused because another tool manages the object: the
 * `data.managed` of the envelope. The person may confirm the change; the request
 * then goes again with the ignore header. Handled once, in `http.ts`.
 */
export const ignoreManagerHeader = 'X-Telescope-Ignore-Manager'

/** Reads the manager out of a failed envelope, or null when it failed for another reason. */
export function managerOf(data: unknown): string | null {
    if (typeof data !== 'object' || data === null) {
        return null
    }
    const managed = (data as { managed?: unknown }).managed
    if (typeof managed !== 'object' || managed === null) {
        return null
    }
    const manager = (managed as { manager?: unknown }).manager
    return typeof manager === 'string' && manager !== '' ? manager : null
}

type Asker = (manager: string) => Promise<boolean>

/** Asks the person whether to change an object that another tool manages. */
export function createManagedGate() {
    let asker: Asker | null = null
    return {
        /** The one place that asks. Returns the unsubscribe. */
        subscribe(next: Asker): () => void {
            asker = next
            return () => {
                if (asker === next) {
                    asker = null
                }
            }
        },
        /** No one to ask means no: the refusal stays. */
        confirm(manager: string): Promise<boolean> {
            return asker ? asker(manager) : Promise.resolve(false)
        },
    }
}

export const managedGate = createManagedGate()

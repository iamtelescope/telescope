import type { ConnectionData } from '@/api/connections'

/** The HTTP ports ClickHouse listens on out of the box, by transport. */
export const CLICKHOUSE_PORT = { plain: 8123, https: 8443 }

/**
 * The port follows the HTTPS switch of a new ClickHouse connection, as long as
 * nobody typed a port. `portTouched` is that fact: true from the first edit of
 * the port field, and it stays true.
 *
 * Only ClickHouse: StarRocks speaks the MySQL protocol on one port with and
 * without TLS. And only a new connection: the port of a stored one is somebody's
 * decision.
 */
export function followHttps(
    kind: string,
    editing: boolean,
    portTouched: boolean,
    prev: ConnectionData,
    next: ConnectionData,
): ConnectionData {
    if (kind !== 'clickhouse' || editing || portTouched) {
        return next
    }
    if (Boolean(next.ssl) === Boolean(prev.ssl) || next.port !== prev.port) {
        return next
    }
    return { ...next, port: next.ssl ? CLICKHOUSE_PORT.https : CLICKHOUSE_PORT.plain }
}

/*
 * Load on one Telescope, to find where it stops coping and what gives first.
 *
 * The rate of requests rises in a straight line from 1 a second to MAX_RATE
 * over RAMP_S seconds, whatever the server answers. The run stops when more
 * than 5% of the requests fail or the 95th percentile passes P95_MS, and the
 * rate at that moment is the ceiling. Once a second the script also reads the
 * Postgres pool of the server from its ops port, so the report says whether
 * the pool was full when the server gave up.
 *
 * MODE picks the request:
 *   whoami  GET /ui/v1/auth/whoami with a session: the session middleware and
 *           the system guardrail, nothing else
 *   grpc    QueryService.QueryLogs with a token: the token, the guardrails of
 *           the system and of the source, ClickHouse
 *   mcp     the query_logs tool on /mcp: the same, through MCP
 *   mixed   all three at once, each at MAX_RATE
 *
 * By default every request is from ONE account, the admin of the stand, and
 * the source has no limit on queries at one time. The counters of the
 * guardrails are rows per account, so this is the worst case for them: a real
 * installation spreads the same load over many rows. Three knobs make the run
 * look like a real installation instead:
 *   ACCOUNTS    this many service accounts, each with its own token; the grpc
 *               and mcp requests go round them (whoami stays one session)
 *   PER_USER    max_concurrent_per_user of the source: queries one account
 *               may run at one time
 *   SOURCE_MAX  max_concurrent of the source: queries all accounts together
 *               may run at one time
 * With a limit on, the guardrail refuses a part of the requests. That is the
 * limit at work, so a refusal is counted apart and is not a failure; what the
 * run then shows is the price of a refusal and what the queries that were let
 * through cost ClickHouse.
 *
 * REPLICAS is the number of Telescopes of the stand (`make load-up
 * REPLICAS=2`). They share the Postgres and the ClickHouse, and there is no
 * balancer: the requests go to the replicas in turn, and a gRPC connection of
 * a VU stays on one. The setup talks to the first replica only.
 *
 * Run with `make load` on the stand of `make load-up`; see the Makefile.
 */
import http from 'k6/http'
import grpc from 'k6/net/grpc'
import exec from 'k6/execution'
import { Counter, Rate, Trend } from 'k6/metrics'

const CONTAINER = __ENV.TELESCOPE_CONTAINER || 'telescope-e2e-telescope'
const REPLICAS = Number(__ENV.REPLICAS || 1)
// The first replica has the plain name, replica n is `<name>-<n>`: the names
// the telescope_container task gives them.
const HOSTS = Array.from({ length: REPLICAS }, (_, index) => (index === 0 ? CONTAINER : `${CONTAINER}-${index + 1}`))
const BASE = `http://${HOSTS[0]}:9898`
const USERNAME = __ENV.TELESCOPE_USER || 'telescope'
const PASSWORD = __ENV.TELESCOPE_PASSWORD || 'telescope'
const SOURCE = __ENV.SOURCE || 'backend-services'

const MODE = __ENV.MODE || 'whoami'
const MAX_RATE = Number(__ENV.MAX_RATE || 500)
const RAMP_S = Number(__ENV.RAMP_S || 120)
const P95_MS = Number(__ENV.P95_MS || 1000)
const ACCOUNTS = Number(__ENV.ACCOUNTS || 1)
const PER_USER = __ENV.PER_USER ? Number(__ENV.PER_USER) : null
const SOURCE_MAX = __ENV.SOURCE_MAX ? Number(__ENV.SOURCE_MAX) : null

const KINDS = MODE === 'mixed' ? ['whoami', 'grpc', 'mcp'] : [MODE]
if (KINDS.some((kind) => !['whoami', 'grpc', 'mcp'].includes(kind))) {
    throw new Error(`MODE is ${MODE}: whoami, grpc, mcp or mixed`)
}

const MCP_PROTOCOL = '2026-07-28'
const COLUMNS = 'Timestamp, SeverityText, Body'
// The golden dump has fixed times, so the window is "everything".
const START = 'now-3650d'
const ROWS = 50

const latency = new Trend('load_latency', true)
const failed = new Rate('load_failed')
// The replica of this request: each kind goes round them on its own count.
function replica() {
    return HOSTS[exec.scenario.iterationInTest % HOSTS.length]
}

const refused = new Counter('load_refused_by_guardrail')
const refusedLatency = new Trend('load_refused_latency', true)
const poolAcquired = new Trend('pool_acquired')
const poolMax = new Trend('pool_max')
const poolWaited = new Trend('pool_waited_acquires_total')
const poolAcquireSeconds = new Trend('pool_acquire_seconds_total')

const scenarios = {
    pool: {
        executor: 'constant-arrival-rate',
        rate: 1,
        timeUnit: '1s',
        duration: `${RAMP_S}s`,
        preAllocatedVUs: 1,
        maxVUs: 2,
        exec: 'pool',
    },
}
const thresholds = { dropped_iterations: ['count<1'] }
for (const kind of KINDS) {
    scenarios[kind] = {
        executor: 'ramping-arrival-rate',
        startRate: 1,
        timeUnit: '1s',
        preAllocatedVUs: 50,
        maxVUs: 2000,
        stages: [{ target: MAX_RATE, duration: `${RAMP_S}s` }],
        exec: kind === 'grpc' ? 'grpcQuery' : kind,
    }
    thresholds[`load_failed{kind:${kind}}`] = [{ threshold: 'rate<0.05', abortOnFail: true, delayAbortEval: '10s' }]
    thresholds[`load_latency{kind:${kind}}`] = [
        { threshold: `p(95)<${P95_MS}`, abortOnFail: true, delayAbortEval: '10s' },
    ]
}

export const options = {
    scenarios,
    thresholds,
    summaryTrendStats: ['min', 'med', 'p(95)', 'p(99)', 'max'],
    // The system guardrails are put back even when a threshold stops the run.
    teardownTimeout: '30s',
}

const grpcClient = new grpc.Client()
let grpcConnected = false

function envelope(response, what) {
    if (response.status !== 200) {
        throw new Error(`${what}: HTTP ${response.status}: ${String(response.body).slice(0, 300)}`)
    }
    const body = response.json()
    if (!body.result || (body.validation && body.validation.result === false)) {
        throw new Error(`${what}: refused: ${JSON.stringify(body.errors)} ${JSON.stringify(body.validation)}`)
    }
    return body.data
}

export function setup() {
    const page = http.get(`${BASE}/login`)
    const jar = http.cookieJar()
    const cookie = (suffix) => {
        const all = jar.cookiesForURL(BASE)
        const name = Object.keys(all).find((key) => key.endsWith(suffix))
        return name ? { name, value: all[name][0] } : null
    }
    const csrf = cookie('csrftoken')
    if (page.status !== 200 || !csrf) {
        throw new Error(`GET /login: HTTP ${page.status}, no csrftoken cookie`)
    }
    const signedIn = http.post(
        `${BASE}/login`,
        { username: USERNAME, password: PASSWORD, _csrf: csrf.value },
        { redirects: 0, headers: { Referer: `${BASE}/login`, Origin: BASE } },
    )
    const session = cookie('sessionid')
    if (signedIn.status !== 303 || !session) {
        throw new Error(`POST /login: HTTP ${signedIn.status}: is the stand up (make load-up)?`)
    }

    const json = {
        headers: {
            'Content-Type': 'application/json',
            'X-CSRFToken': cookie('csrftoken').value,
            Referer: `${BASE}/`,
            Origin: BASE,
        },
    }
    const token = envelope(
        http.post(`${BASE}/ui/v1/auth/api-tokens`, JSON.stringify({ name: `load-${Date.now()}` }), json),
        'make a token',
    ).token

    // A limit that no run reaches, so that every call still goes through the
    // counter in Postgres, as it does on an installation that has a limit.
    const high = { requests: 1000000, period_ms: 1000 }
    envelope(
        http.patch(
            `${BASE}/ui/v1/guardrails/system`,
            JSON.stringify({ api_rate_per_user: high, mcp_rate_per_user: high }),
            json,
        ),
        'set the system guardrails',
    )
    // A new source lets one account run 10 queries at once. With no knob all
    // the load is one account, so that limit would be the ceiling: it is
    // lifted. PER_USER and SOURCE_MAX put the limits of the run in its place.
    const guardrails = `${BASE}/ui/v1/sources/${SOURCE}/guardrails`
    const current = envelope(http.get(guardrails), 'read the source guardrails')
    envelope(
        http.patch(
            guardrails,
            JSON.stringify({ ...current.guardrails, max_concurrent_per_user: PER_USER, max_concurrent: SOURCE_MAX }),
            json,
        ),
        'set the concurrency limits of the source',
    )

    // One account is the admin. More accounts are service accounts that may
    // read the source, each with a token of its own, so each has its own rows
    // in the counters of the guardrails.
    const tokens = [token]
    const accounts = []
    if (ACCOUNTS > 1) {
        tokens.pop()
        const expires = new Date(Date.now() + 24 * 3600 * 1000).toISOString()
        for (let i = 0; i < ACCOUNTS; i++) {
            const slug = `load-${Date.now()}-${i}`
            envelope(
                http.post(`${BASE}/ui/v1/service-accounts`, JSON.stringify({ slug, description: 'load test' }), json),
                `make the service account ${slug}`,
            )
            accounts.push(slug)
            envelope(
                http.post(
                    `${BASE}/ui/v1/sources/${SOURCE}/grant-role`,
                    JSON.stringify({ subject: { kind: 'service_account', name: slug }, role: 'tlsc-user' }),
                    json,
                ),
                `let ${slug} read the source`,
            )
            tokens.push(
                envelope(
                    http.post(
                        `${BASE}/ui/v1/service-accounts/${slug}/tokens`,
                        JSON.stringify({
                            name: 'load',
                            mode: 'scoped',
                            expires_at: expires,
                            scopes: [{ kind: 'source', object: SOURCE, permissions: ['read', 'use'] }],
                        }),
                        json,
                    ),
                    `make a token of ${slug}`,
                ).token,
            )
        }
    }

    return { tokens, accounts, session: { [session.name]: session.value }, csrf: json.headers['X-CSRFToken'] }
}

// The token of the next account: the requests go round the accounts.
function tokenOf(data) {
    return data.tokens[exec.scenario.iterationInTest % data.tokens.length]
}

export function teardown(data) {
    const params = {
        headers: {
            'Content-Type': 'application/json',
            'X-CSRFToken': data.csrf,
            Referer: `${BASE}/`,
            Origin: BASE,
        },
        cookies: { ...data.session, csrftoken: data.csrf },
    }
    http.patch(
        `${BASE}/ui/v1/guardrails/system`,
        JSON.stringify({ api_rate_per_user: null, mcp_rate_per_user: null }),
        params,
    )
    for (const slug of data.accounts) {
        http.del(`${BASE}/ui/v1/service-accounts/${slug}`, null, params)
    }
}

// The first failure of each VU goes to the output: what the server said is
// what tells a limit of the server from a limit of something behind it.
let sampled = false
function sample(message) {
    if (!sampled && __VU <= 5) {
        sampled = true
        console.error(message.slice(0, 500))
    }
}

// A refusal by a guardrail is the limit at work, not a failure of the server.
// Its latency goes to a trend of its own: a refusal is fast, and would hide
// what the queries that ran cost.
function record(kind, startedAt, ok, guardrail) {
    if (guardrail) {
        refused.add(1, { kind })
        refusedLatency.add(Date.now() - startedAt, { kind })
        failed.add(false, { kind })
        return
    }
    latency.add(Date.now() - startedAt, { kind })
    failed.add(!ok, { kind })
}

export function whoami(data) {
    const startedAt = Date.now()
    const response = http.get(`http://${replica()}:9898/ui/v1/auth/whoami`, {
        // The session of setup: a VU has no cookies of its own.
        cookies: data.session,
        timeout: '30s',
    })
    if (response.status !== 200) {
        sample(`whoami: HTTP ${response.status}: ${String(response.body)}`)
    }
    record('whoami', startedAt, response.status === 200, response.status === 429)
}

export function grpcQuery(data) {
    if (!grpcConnected) {
        const metadata = { authorization: `Bearer ${data.tokens[0]}` }
        // One connection for the life of the VU, so the VUs are spread instead.
        grpcClient.connect(`${HOSTS[__VU % HOSTS.length]}:9900`, {
            plaintext: true,
            reflect: true,
            reflectMetadata: metadata,
        })
        grpcConnected = true
    }
    const startedAt = Date.now()
    const response = grpcClient.invoke(
        'telescope.v1.QueryService/QueryLogs',
        { source: SOURCE, query: { columns: COLUMNS }, start: START, page_size: ROWS },
        { metadata: { authorization: `Bearer ${tokenOf(data)}` }, timeout: '30s' },
    )
    const ok = response && response.status === grpc.StatusOK
    if (!ok) {
        sample(`grpc: status ${response && response.status}: ${JSON.stringify(response && response.error)}`)
    }
    record('grpc', startedAt, ok, response && response.status === grpc.StatusResourceExhausted)
}

export function mcp(data) {
    const startedAt = Date.now()
    const response = http.post(
        `http://${replica()}:9898/mcp`,
        JSON.stringify({
            jsonrpc: '2.0',
            id: 1,
            method: 'tools/call',
            params: {
                _meta: {
                    'io.modelcontextprotocol/protocolVersion': MCP_PROTOCOL,
                    'io.modelcontextprotocol/clientInfo': { name: 'telescope-load', version: '1' },
                    'io.modelcontextprotocol/clientCapabilities': {},
                },
                name: 'query_logs',
                arguments: { source: SOURCE, columns: COLUMNS, start: START, limit: ROWS },
            },
        }),
        {
            headers: {
                'Content-Type': 'application/json',
                Accept: 'application/json, text/event-stream',
                'MCP-Protocol-Version': MCP_PROTOCOL,
                'Mcp-Method': 'tools/call',
                'Mcp-Name': 'query_logs',
                Authorization: `Bearer ${tokenOf(data)}`,
            },
            timeout: '30s',
        },
    )
    // The system guardrail answers with HTTP 429. A guardrail of the source
    // answers inside the tool result, which names the limit.
    let ok = false
    let guardrail = response.status === 429
    if (response.status === 200) {
        try {
            const result = response.json().result
            ok = Boolean(result) && result.isError !== true
            guardrail = Boolean(result) && result.isError === true && /limit/i.test(JSON.stringify(result.content))
        } catch (_) {
            ok = false
        }
    }
    if (!ok && !guardrail) {
        sample(`mcp: HTTP ${response.status}: ${String(response.body)}`)
    }
    record('mcp', startedAt, ok, guardrail)
}

function metric(text, name) {
    const match = text.match(new RegExp(`^${name}(?:\\{[^}]*\\})? ([0-9.eE+-]+)$`, 'm'))
    return match ? Number(match[1]) : null
}

// Each replica has a pool of its own. The report shows the fullest one at
// each second, and the waiting of all of them together.
export function pool() {
    const texts = HOSTS.map((host) => http.get(`http://${host}:9901/metrics`, { timeout: '5s' }))
        .filter((response) => response.status === 200)
        .map((response) => String(response.body))
    if (texts.length === 0) {
        return
    }
    const add = (trend, name, combine) => {
        const values = texts.map((text) => metric(text, name)).filter((value) => value !== null)
        if (values.length > 0) {
            trend.add(combine(values))
        }
    }
    const most = (values) => Math.max(...values)
    const sum = (values) => values.reduce((total, value) => total + value, 0)
    add(poolAcquired, 'telescope_db_pool_acquired_connections', most)
    add(poolMax, 'telescope_db_pool_max_connections', most)
    add(poolWaited, 'telescope_db_pool_waited_acquires_total', sum)
    add(poolAcquireSeconds, 'telescope_db_pool_acquire_seconds_total', sum)
}

export function handleSummary(data) {
    const value = (name, stat) => {
        const found = data.metrics[name]
        return found && found.values[stat] !== undefined ? found.values[stat] : null
    }
    const show = (number, digits = 0) => (number === null ? '-' : number.toFixed(digits))

    const seconds = data.state.testRunDurationMs / 1000
    const stopped = seconds < RAMP_S - 1
    const rate = Math.min(MAX_RATE, 1 + ((MAX_RATE - 1) * seconds) / RAMP_S)
    const lines = [
        '',
        `mode ${MODE}: 1 to ${MAX_RATE} requests a second over ${RAMP_S} s, stop at p95 ${P95_MS} ms or 5% failed`,
        stopped
            ? `STOPPED after ${show(seconds)} s, at about ${show(rate)} requests a second for each kind`
            : `NOT STOPPED: the server held ${MAX_RATE} requests a second for each kind; raise MAX_RATE`,
        '',
        'kind      requests   failed   refused   med ms   p95 ms   p99 ms   max ms',
    ]
    for (const kind of KINDS) {
        const of = (name) => `${name}{kind:${kind}}`
        // A sub-metric is in the summary only when a threshold names it; these
        // two have one. The refusals have none, so they are the total.
        const failures = data.metrics[of('load_failed')]
        const count = failures ? failures.values.passes + failures.values.fails : null
        lines.push(
            [
                kind.padEnd(8),
                show(count).padStart(9),
                (failures ? `${show(failures.values.rate * 100, 1)}%` : '-').padStart(8),
                (KINDS.length === 1 ? show(value('load_refused_by_guardrail', 'count') || 0) : 'see below').padStart(9),
                show(value(of('load_latency'), 'med')).padStart(8),
                show(value(of('load_latency'), 'p(95)')).padStart(8),
                show(value(of('load_latency'), 'p(99)')).padStart(8),
                show(value(of('load_latency'), 'max')).padStart(8),
            ].join(' '),
        )
    }
    if (KINDS.length > 1) {
        lines.push(`refused by a guardrail, all kinds: ${show(value('load_refused_by_guardrail', 'count') || 0)}`)
    }
    lines.push(
        '',
        `accounts: ${ACCOUNTS}; queries at one time: ${PER_USER === null ? 'no limit' : PER_USER} for an account, ${SOURCE_MAX === null ? 'no limit' : SOURCE_MAX} for the source`,
        'the times above are of the requests that were not refused',
    )
    if (value('load_refused_latency', 'med') !== null) {
        lines.push(
            `a refusal took: median ${show(value('load_refused_latency', 'med'))} ms, p95 ${show(value('load_refused_latency', 'p(95)'))} ms, max ${show(value('load_refused_latency', 'max'))} ms`,
        )
    }
    const waitedFirst = value('pool_waited_acquires_total', 'min')
    const waitedLast = value('pool_waited_acquires_total', 'max')
    const waitFirst = value('pool_acquire_seconds_total', 'min')
    const waitLast = value('pool_acquire_seconds_total', 'max')
    lines.push(
        '',
        `replicas: ${REPLICAS}${REPLICAS > 1 ? '; the pool below is the fullest replica, the waiting is of all of them' : ''}`,
        `Postgres pool: at most ${show(value('pool_acquired', 'max'))} of ${show(value('pool_max', 'max'))} connections in use, median ${show(value('pool_acquired', 'med'))}`,
        `  requests that waited for a connection: ${waitedLast === null ? '-' : show(waitedLast - waitedFirst)}`,
        `  time spent taking connections: ${waitLast === null ? '-' : show(waitLast - waitFirst, 1)} s`,
        `requests the generator could not start (not the server's fault): ${show(value('dropped_iterations', 'count') || 0)}`,
        '',
    )
    return { stdout: lines.join('\n') }
}

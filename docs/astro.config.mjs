// @ts-check
import { defineConfig } from 'astro/config'
import starlight from '@astrojs/starlight'
import starlightImageZoom from 'starlight-image-zoom'

import sitemap from '@astrojs/sitemap'

const enableGA = process.env.ENABLE_GA === 'true'
const gaMeasurementId = process.env.GA_MEASUREMENT_ID

const gaHead =
    enableGA && gaMeasurementId
        ? [
              {
                  tag: 'script',
                  attrs: {
                      async: true,
                      src: `https://www.googletagmanager.com/gtag/js?id=${gaMeasurementId}`,
                  },
              },
              {
                  tag: 'script',
                  content: `
            window.dataLayer = window.dataLayer || [];
            function gtag(){dataLayer.push(arguments);}
            gtag('js', new Date());
            gtag('config', '${gaMeasurementId}');
        `,
              },
          ]
        : []

// https://astro.build/config
export default defineConfig({
    site: 'https://docs.iamtelescope.net',
    integrations: [
        starlight({
            title: 'Telescope',
            description: 'Telescope is a web application that provides an intuitive interface for exploring log data.',
            head: [
                // Chakra Petch is the app's own wordmark face (ui/index.html,
                // ui/src/app/AppShell.module.css) -- loaded here too so the site
                // title reads as the same mark rather than a look-alike substitute.
                { tag: 'link', attrs: { rel: 'preconnect', href: 'https://fonts.googleapis.com' } },
                { tag: 'link', attrs: { rel: 'preconnect', href: 'https://fonts.gstatic.com', crossorigin: true } },
                {
                    tag: 'link',
                    attrs: {
                        rel: 'stylesheet',
                        href: 'https://fonts.googleapis.com/css2?family=Chakra+Petch:wght@600&display=swap',
                    },
                },
                // The SVG favicon follows the colour scheme by itself; the .ico is
                // for a browser that takes no SVG favicon.
                { tag: 'link', attrs: { rel: 'icon', href: '/favicon.ico', sizes: '32x32' } },
                ...gaHead,
            ],
            // The app's own mark (ui/src/assets), one drawing per theme: the
            // light greys of the dark one do not read on a white header.
            logo: {
                light: './src/assets/site-mark-light.svg',
                dark: './src/assets/site-mark-dark.svg',
                replacesTitle: false,
            },
            social: [
                {
                    icon: 'github',
                    label: 'GitHub',
                    href: 'https://github.com/iamtelescope/telescope',
                },
            ],
            favicon: '/favicon.svg',
            customCss: ['./src/styles/custom.css'],
            tableOfContents: {
                minHeadingLevel: 2,
                maxHeadingLevel: 4,
            },
            // Click-to-fullsize for every doc screenshot, Markdown, HTML <img> and
            // <Picture> alike -- no page markup changes needed. Pinned to 0.13.x:
            // 0.14+ requires @astrojs/starlight >=0.38, one below >=0.42 for the
            // latest, and this site is still on 0.34.4.
            plugins: [starlightImageZoom()],
            sidebar: [
                { label: 'Introduction', slug: 'index' },
                {
                    label: 'Setup',
                    items: [
                        { label: 'Overview', slug: 'setup' },
                        { label: 'Development', slug: 'setup/development' },
                        { label: 'Configuration', slug: 'setup/config' },
                        { label: 'Monitoring', slug: 'setup/monitoring' },
                        { label: 'Kubernetes with Helm', slug: 'setup/kubernetes' },
                        { label: 'Connecting an MCP client', slug: 'setup/mcp-clients' },
                    ],
                },
                {
                    label: 'Concepts',
                    items: [
                        { label: 'Authentication & authorization', slug: 'concepts/auth' },
                        { label: 'Security model', slug: 'concepts/security' },
                        { label: 'Roles and permissions', slug: 'concepts/roles' },
                        { label: 'Identifiers', slug: 'concepts/identifiers' },
                        { label: 'Service accounts and API tokens', slug: 'concepts/service-accounts' },
                        { label: 'MCP connections', slug: 'concepts/mcp-connections' },
                        { label: 'MCP tools', slug: 'concepts/mcp-tools' },
                        { label: 'Exploring logs with an agent', slug: 'concepts/mcp-explore-logs' },
                        { label: 'Connections', slug: 'concepts/connection' },
                        { label: 'Data sources', slug: 'concepts/source' },
                        { label: 'Severity rules', slug: 'concepts/severity-rules' },
                        { label: 'Metadata collection', slug: 'concepts/metadata-collection' },
                        { label: 'Querying data', slug: 'concepts/querying' },
                        { label: 'Guardrails', slug: 'concepts/guardrails' },
                        { label: 'Audit log', slug: 'concepts/audit-log' },
                        { label: 'Releases', slug: 'concepts/releases' },
                    ],
                },
                {
                    label: 'API',
                    items: [
                        { label: 'Overview and services', slug: 'api' },
                        { label: 'List filters', slug: 'api/filters' },
                        { label: 'Go client', slug: 'api/go-client' },
                    ],
                },
                {
                    label: 'Command line',
                    items: [{ label: 'telescopectl', slug: 'cli' }],
                },
                {
                    label: 'Terraform',
                    items: [{ label: 'Terraform provider', slug: 'terraform' }],
                },
                {
                    label: 'User interface',
                    items: [
                        {
                            label: 'Connection configuration',
                            items: [
                                { label: 'Overview', slug: 'ui/connection' },
                                { label: 'Creating a ClickHouse connection', slug: 'ui/connection/clickhouse' },
                                { label: 'Creating a Kubernetes connection', slug: 'ui/connection/kubernetes' },
                                { label: 'Creating a StarRocks connection', slug: 'ui/connection/starrocks' },
                                { label: 'Creating a Docker connection', slug: 'ui/connection/docker' },
                            ],
                        },
                        {
                            label: 'Source configuration',
                            items: [
                                { label: 'Overview', slug: 'ui/source' },
                                { label: 'Creating a ClickHouse source', slug: 'ui/source/clickhouse' },
                                { label: 'Creating a Kubernetes source', slug: 'ui/source/kubernetes' },
                                { label: 'Creating a StarRocks source', slug: 'ui/source/starrocks' },
                                { label: 'Creating a Docker source', slug: 'ui/source/docker' },
                            ],
                        },
                        { label: 'Users and access', slug: 'ui/users' },
                        {
                            label: 'Logs explorer',
                            items: [
                                { label: 'Overview', slug: 'ui/explorer' },
                                { label: 'Columns input', slug: 'ui/explorer/columns' },
                                { label: 'Query input', slug: 'ui/explorer/query' },
                                { label: 'Raw query input', slug: 'ui/explorer/raw_query' },
                                { label: 'Saved views', slug: 'ui/explorer/saved_views' },
                            ],
                        },
                    ],
                },
                {
                    label: 'How-to guides',
                    items: [
                        { label: 'Demo logs setup', slug: 'howto/demologs' },
                        { label: 'Reading Kubernetes pod logs', slug: 'howto/kubernetes' },
                        { label: 'Severity rules by example', slug: 'howto/severity-rules' },
                        { label: 'Database migrations', slug: 'howto/migrations' },
                        { label: 'Upgrading from 0.0.x', slug: 'howto/upgrading-from-0-0-x' },
                        { label: 'Running behind a reverse proxy', slug: 'howto/reverse-proxy' },
                        { label: 'Sign in with an OIDC provider', slug: 'howto/oidc' },
                    ],
                },
                { label: 'Changelog', slug: 'changelog' },
                {
                    label: 'Development',
                    collapsed: true,
                    items: [
                        {
                            label: 'Architecture',
                            collapsed: true,
                            items: [
                                {
                                    label: 'Server',
                                    collapsed: true,
                                    items: [
                                        { label: 'Overview', slug: 'development/architecture/server' },
                                        {
                                            label: 'Layers and import rules',
                                            slug: 'development/architecture/server/layering',
                                        },
                                        { label: 'Data access', slug: 'development/architecture/server/data-access' },
                                        { label: 'HTTP layer', slug: 'development/architecture/server/http-layer' },
                                        {
                                            label: 'List endpoints',
                                            slug: 'development/architecture/server/list-endpoints',
                                        },
                                        {
                                            label: 'Auth and sessions',
                                            slug: 'development/architecture/server/auth-and-sessions',
                                        },
                                        {
                                            label: 'Config and lifecycle',
                                            slug: 'development/architecture/server/config-and-lifecycle',
                                        },
                                        {
                                            label: 'Background workers',
                                            slug: 'development/architecture/server/background-workers',
                                        },
                                        {
                                            label: 'Observability',
                                            slug: 'development/architecture/server/observability',
                                        },
                                        {
                                            label: 'Build and pipeline',
                                            slug: 'development/architecture/server/build-and-pipeline',
                                        },
                                        {
                                            label: 'Adding a feature',
                                            slug: 'development/architecture/server/adding-features',
                                        },
                                    ],
                                },
                                { label: 'API', slug: 'development/architecture/api' },
                                {
                                    label: 'UI',
                                    collapsed: true,
                                    items: [
                                        { label: 'Overview', slug: 'development/architecture/ui' },
                                        {
                                            label: 'Pages and components',
                                            slug: 'development/architecture/ui/pages-and-components',
                                        },
                                        { label: 'Talking to the server', slug: 'development/architecture/ui/server' },
                                        { label: 'State', slug: 'development/architecture/ui/state' },
                                        { label: 'Lists', slug: 'development/architecture/ui/lists' },
                                        { label: 'Testing', slug: 'development/architecture/ui/testing' },
                                    ],
                                },
                                { label: 'CLI', slug: 'development/architecture/cli' },
                            ],
                        },
                    ],
                },
            ],
        }),
        sitemap(),
    ],
})

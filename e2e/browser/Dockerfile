# The browser test image: Playwright's own image plus this project's runner and
# specs.
#
# Baked rather than mounted because this runs in CI, where there is no host
# directory to mount and the specs never change mid-run. The build is cheap --
# the browsers come from the base image and the npm layer is cached unless
# package.json changes.
#
# Build from this directory:
#
#   docker build -t telescope-e2e-browser-tests:dev e2e/browser
#
# Layout inside the image, which the spec mount in browser_smoke depends on:
#   /app/node_modules   the runner (baked, never mounted over)
#   /app/specs          the specs   (mountable for local iteration)
#   /app/test-results   artifacts   (mounted out, so video survives --rm)
FROM mcr.microsoft.com/playwright:v1.63.0-noble

WORKDIR /app

# Browsers ship in the base image; this must not pull another copy.
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright

# Manifest first so the install layer survives a spec edit.
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY playwright.config.ts ./
COPY specs ./specs

# Overridden by the task; spelled out so `docker run` on the image alone works.
CMD ["npx", "playwright", "test"]

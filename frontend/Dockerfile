# syntax=docker/dockerfile:1
#
# arbiter-web: the Arbiter screen as its own small web image (U35, U53).
# Build context is this folder:
#
#   docker build -t arbiter-web frontend
#
# No address variable is set, so the screen calls /api/v1 on its own name
# (src/lib/api.ts). The build fails if the output holds an absolute URL to a
# machine (docker/check-no-absolute-urls.sh).

# node:22-bookworm-slim (multi-arch index digest)
FROM node@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN env -u VITE_ARBITER_API_BASE_URL -u VITE_GATEKEEPER_API_BASE_URL npm run build \
 && sh docker/check-no-absolute-urls.sh dist

# nginxinc/nginx-unprivileged:1.28-alpine (multi-arch index digest):
# stock nginx, runs as uid 101, listens on 8080.
FROM nginxinc/nginx-unprivileged@sha256:7377697a821c131a924a7105fafbe7414db4e9fcc77a6f08f776f33f141ec3f8
COPY docker/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/ || exit 1

# The web image: build the SPA, then serve it with nginx (D-019).
# Build context is this directory (web/).
FROM node:22-alpine AS build
WORKDIR /app
# The manifests first, so the install layer is cached until a dependency changes.
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
# `build` type-checks before it bundles, so a type error fails the image.
RUN npm run build

FROM nginx:1.27-alpine
COPY nginx/nginx.conf /etc/nginx/conf.d/default.conf
COPY nginx/security-headers.conf /etc/nginx/snippets/security-headers.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
# 127.0.0.1, not localhost: busybox wget may try ::1 first and nginx listens on IPv4 only.
HEALTHCHECK --interval=10s --timeout=3s --retries=5 CMD wget -q -O /dev/null http://127.0.0.1/healthz || exit 1

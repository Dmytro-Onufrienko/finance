# syntax=docker/dockerfile:1

# 1. TypeScript type-check + esbuild bundle (Node only here, never at runtime)
FROM node:24-slim AS js
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY tsconfig.json ./
COPY web/ts ./web/ts
RUN npx tsc \
 && npx esbuild web/ts/main.ts --bundle --splitting --format=esm --target=es2022 \
      --outdir=static/js --entry-names=app --chunk-names=chunks/[name]-[hash] --minify

# 2. templ generate, Tailwind (standalone CLI), Go build
FROM golang:1.27.1-bookworm AS build
ARG TARGETARCH
ARG TAILWIND_VERSION=v4.3.3
WORKDIR /src
RUN case "$TARGETARCH" in amd64) tw=x64 ;; arm64) tw=arm64 ;; *) echo "unsupported arch $TARGETARCH" && exit 1 ;; esac \
 && curl -sSfL -o /usr/local/bin/tailwindcss \
      "https://github.com/tailwindlabs/tailwindcss/releases/download/${TAILWIND_VERSION}/tailwindcss-linux-${tw}" \
 && chmod +x /usr/local/bin/tailwindcss
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=js /src/static/js ./static/js
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go tool templ generate \
 && cp -R web/static/. static/ \
 && tailwindcss -i web/css/app.css -o static/css/app.css --minify \
 && find static -type f \( -name '*.js' -o -name '*.css' -o -name '*.svg' \) -exec gzip -kf9n {} \; \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# 3. Runtime: static binary only (tzdata is embedded via time/tzdata)
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
ENV APP_ENV=production APP_ADDR=:8080 DB_PATH=/data/finance.db BACKUP_DIR=/backups
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/server"]

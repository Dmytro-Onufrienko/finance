SHELL := /bin/bash
-include .env
export

BIN      := $(CURDIR)/bin
TAILWIND := $(BIN)/tailwindcss
GOLANGCI := $(BIN)/golangci-lint
TEMPL    := go tool templ

TAILWIND_VERSION := v4.3.3
GOLANGCI_VERSION := v2.13.2

TW_OS   := $(shell uname -s | tr A-Z a-z | sed 's/darwin/macos/')
TW_ARCH := $(shell uname -m | sed 's/x86_64/x64/;s/aarch64/arm64/')

ESBUILD_FLAGS := web/ts/main.ts --bundle --splitting --format=esm --target=es2022 --outdir=static/js --entry-names=app --chunk-names=chunks/[name]-[hash]

.PHONY: tools dev dev-templ dev-css dev-js generate assets css js gzip typecheck lint test build docker-build docker-up backup-now create-user fetch-inzhur clean

## tools: download tailwind standalone + golangci-lint into ./bin, npm deps
tools:
	@mkdir -p $(BIN)
	curl -sSfL -o $(TAILWIND) https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-$(TW_OS)-$(TW_ARCH)
	chmod +x $(TAILWIND)
	curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh | sh -s -- -b $(BIN) $(GOLANGCI_VERSION)
	npm ci

## dev: templ watch + go run with live-reload proxy, tailwind & esbuild watchers
dev dev-templ: export APP_ENV := development
dev dev-templ: export DB_PATH := ./data/finance.db
dev dev-templ: export BACKUP_DIR := ./backups
dev dev-templ: export TRUSTED_PROXY := false
dev dev-templ: export APP_PUBLIC_URL :=
dev: assets
	@# A server left over from a previous run (its own process group survives
	@# Ctrl+C) would keep the port and serve stale code — stop it first.
	@lsof -nP -t -iTCP$(APP_ADDR) -sTCP:LISTEN | xargs kill 2>/dev/null || true
	$(MAKE) -j3 dev-templ dev-css dev-js

dev-templ:
	$(TEMPL) generate --watch --proxy="http://localhost$(APP_ADDR)" --open-browser=false \
		--watch-pattern='(.+\.go$$)|(.+\.templ$$)|(.+_templ\.txt$$)|(/static/.+\.(css|js)$$)' \
		--cmd="go run ./cmd/server"

dev-css:
	$(TAILWIND) -i web/css/app.css -o static/css/app.css --watch=always

dev-js:
	npx esbuild $(ESBUILD_FLAGS) --sourcemap --watch=forever

generate:
	$(TEMPL) generate

## assets: copy vendored static files (htmx, fonts, templui js, favicon)
assets:
	@mkdir -p static
	cp -R web/static/. static/

css:
	$(TAILWIND) -i web/css/app.css -o static/css/app.css --minify

js:
	rm -rf static/js
	npx esbuild $(ESBUILD_FLAGS) --minify

gzip:
	find static -type f \( -name '*.js' -o -name '*.css' -o -name '*.svg' \) -exec gzip -kf9n {} \;

typecheck:
	npx tsc

lint: generate assets
	$(GOLANGCI) run ./...
	$(TEMPL) fmt -fail internal

test: generate assets
	go test ./...

build: generate assets css js gzip
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN)/server ./cmd/server

docker-build:
	docker compose build

docker-up:
	docker compose up -d

## backup-now / create-user / fetch-inzhur run inside the running container (prod data)
backup-now:
	docker compose exec finance /server backup-now

create-user:
	@test -n "$(USERNAME)" || (echo "usage: make create-user USERNAME=name" && exit 1)
	docker compose exec finance /server create-user --username $(USERNAME)

## fetch-inzhur KIND=price|dividend|backfill: collect Inzhur fund data now
fetch-inzhur:
	docker compose exec finance /server fetch-inzhur --kind=$(or $(KIND),price)

clean:
	rm -rf static bin/server

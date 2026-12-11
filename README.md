# GophKeeper

Менеджер паролей: gRPC-сервер с PostgreSQL и консольный клиент под Windows, Linux и macOS. Данные шифрует
клиент, сервер хранит только шифротекст.

Проект в разработке, разделы README появляются вместе с кодом.

## Сборка

Нужен Go 1.26.

```bash
make build
```

Клиент `gophkeeper` и сервер `server` появятся в каталоге `dist/`. Без `make` те же шаги выглядят так:

```bash
PKG=github.com/mgfan1/gophkeeper/internal/buildinfo
go build -ldflags "-X $PKG.Version=$(git describe --tags --always --dirty) -X $PKG.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X $PKG.Commit=$(git rev-parse --short HEAD)" -o dist/ ./cmd/gophkeeper ./cmd/server
```

Клиент под linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 и windows/amd64 собирает `make build-all`.

## Версия

```
$ dist/gophkeeper version
Build version: v0.1.0
Build date: 2026-12-14T09:00:00Z
Build commit: 1a2b3c4
```

Если клиент собран без `-ldflags`, вместо значений печатается `N/A`.

## Тесты и проверки

```bash
go test ./...
make check
```

`make check` собирает проект, запускает `go vet`, цель `lint` и тесты. Тесты с базой без переменной
`TEST_DATABASE_DSN` пропускаются, поэтому ни база, ни Docker для `make check` не нужны.

Цель `lint` запускает golangci-lint закреплённой версии, `statictest`, проверку gofmt, `go mod tidy -diff`,
поиск запрещённых конструкций, `exitcheck` и `godoccheck`. Пути к трём локальным инструментам задают переменные:

```bash
make check STATICTEST=/path/to/statictest EXITCHECK=/path/to/exitcheck GODOCCHECK=/path/to/godoccheck
```

Если `exitcheck` или `godoccheck` под рукой нет, проверку можно пропустить: `EXITCHECK=true` или `GODOCCHECK=true`.

Порядок работы: правка добавляется в индекс через `git add`, затем запускается `make check`, коммит делается только
при зелёном результате. gofmt, `go mod tidy -diff` и поиск по коду смотрят содержимое индекса, то есть ровно то,
что уйдёт в коммит.

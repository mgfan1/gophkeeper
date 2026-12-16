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

## Протокол

Клиент и сервер общаются по gRPC, контракт описан в `internal/proto/gophkeeper.proto`, пакет protobuf
`gophkeeper.v1`.

- `Auth`: `Register` и `Login`, вызываются без токена.
- `Vault`: `CreateItem`, `UpdateItem`, `DeleteItem`, `GetItem`, стрим записей `ListItems`, загрузка файла стримом
  кусков `UploadFile` и скачивание стримом `DownloadFile`.

Правила полей (каноническая форма id, `expected_version`, размер и куски файла) записаны в комментариях `.proto`,
сводка с кодами ответов печатается командой `go doc ./internal/proto`.

Код в `internal/proto` сгенерирован и лежит в репозитории. Для повторной генерации нужны `protoc` 36.2,
`protoc-gen-go` v1.36.12 и `protoc-gen-go-grpc` v1.6.2:

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
make proto
```

Архив `protoc` распаковывается целиком: каталог `include` должен лежать рядом с `bin`, иначе `protoc` не найдёт
`google/protobuf/timestamp.proto`. Без `make` та же генерация запускается командой `go generate ./internal/proto`.
Моки mockery для тестов создаёт `make mocks`.

Комментарии к сервисам, методам, сообщениям и полям пишутся в `.proto`, генератор переносит их в godoc. У
аксессоров, билдеров и методов `Unimplemented*Server` генератор комментариев не ставит, а сгенерированный файл
вручную не правится. Поэтому файлы с пометкой `Code generated ... DO NOT EDIT.` исключены из проверки godoc.

## Сервер

| Флаг | Переменная | По умолчанию | Значение |
|---|---|---|---|
| `-a` | `ADDRESS` | `:3200` | адрес `host:port`, порт от 0 до 65535 |
| `-d` | `DATABASE_URI` | обязателен | строка подключения к PostgreSQL |
| `-jwt-secret-file` | `JWT_SECRET` | обязателен | файл с секретом JWT или сам секрет, не короче 32 байт |
| `-tls-cert` | `TLS_CERT` | обязателен | файл сертификата TLS |
| `-tls-key` | `TLS_KEY` | обязателен | файл ключа TLS |
| `-max-file-size` | `MAX_FILE_SIZE` | `67108864` | предел размера файла в байтах, от 1024 до 1073741824 |
| `-shutdown-timeout` | `SHUTDOWN_TIMEOUT` | `10s` | срок ожидания вызовов при остановке, от `1s` до `5m` |
| `-log-level` | `LOG_LEVEL` | `info` | `debug`, `info`, `warn` или `error` |

Непустая переменная окружения перекрывает флаг, пустая считается незаданной. Исключение одно: секрет JWT задаётся
ровно одним источником, переменной `JWT_SECRET` или файлом из `-jwt-secret-file`, оба сразу дают ошибку. Флага с
самим секретом нет, потому что аргументы процесса видны в списке процессов. По той же причине строку подключения с
паролем лучше передавать через `DATABASE_URI`, а не через `-d`.

Все параметры сервер проверяет до подключения к базе и пишет каждую ошибку отдельной строкой лога. Лог идёт в
stderr строками JSON. Конфигурация, строка подключения, секрет и пути к ключам в лог не попадают. При старте сервер
ждёт базу до 30 сек, применяет миграции и только потом открывает порт.

```bash
DATABASE_URI='postgres://gophkeeper:password@localhost:5432/gophkeeper' \
JWT_SECRET="$(openssl rand -hex 32)" \
TLS_CERT=certs/server.crt TLS_KEY=certs/server.key \
dist/server
```

Мастер-пароль на сервер не уходит: клиент выводит из него ключ входа, сервер хранит только bcrypt от этого ключа и
выдаёт токен JWT на 24 часа. Регистрация с занятым логином отвечает «логин занят»: иначе пользователь не узнает,
почему она не прошла. Вход с неизвестным логином отвечает тем же текстом и примерно за то же время, что вход с
неверным мастер-паролем. Без токена доступны только регистрация, вход и проверка здоровья `grpc.health.v1`.

Записи сервер хранит зашифрованными и их содержимого не видит. Шифротекст записи занимает от 1 байта до 64 КиБ,
большие данные передаются файлами. Id записи создаёт клиент, версия начинается с 1 и растёт на 1 с каждой правкой.
Правка и удаление называют версию, которую видел клиент. Если запись успели изменить на другом устройстве, сервер
отвечает `Aborted` и ничего не меняет. Повтор вызова после таймаута безопасен: повтор создания или правки с теми же
байтами получает тот же ответ, а повтор удаления получает `NotFound`, и клиент считает его успехом. Чужая запись
отвечает `NotFound`, как несуществующая. Список записей не снимок: запись, которую изменили во время чтения списка,
может в него не попасть, следующий список её покажет. Откат записи к старой версии злонамеренным сервером клиент не
заметит: для этого нужно локальное состояние, а клиент работает только онлайн.

По первому `SIGINT` или `SIGTERM` сервер перестаёт принимать вызовы и ждёт начатые не дольше `SHUTDOWN_TIMEOUT`.
Если они не успели, сервер прерывает их, ждёт выхода обработчиков и только после этого закрывает подключения к базе.
Второй сигнал завершает процесс сразу.

## Тесты и проверки

```bash
go test ./...
make check
```

`make check` собирает проект, запускает `go vet`, цель `lint` и тесты. Тесты с базой без переменной
`TEST_DATABASE_DSN` пропускаются, поэтому ни база, ни Docker для `make check` не нужны. Чтобы прогнать и их, нужен
сервер PostgreSQL 16, каждый тестовый пакет создаёт на нём свою базу `gophkeeper_test_*` и удаляет её в конце:

```bash
docker run -d --name gophkeeper-test-pg -e POSTGRES_PASSWORD=postgres -p 127.0.0.1:15432:5432 postgres:16
export TEST_DATABASE_DSN='postgres://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable'
go test ./...
```

Если тестовый бинарь прервали, его база остаётся. Удалить все такие базы:

```bash
psql "$TEST_DATABASE_DSN" -Atc "SELECT format('DROP DATABASE %I WITH (FORCE);', datname) FROM pg_database WHERE datname LIKE 'gophkeeper_test_%'" | psql "$TEST_DATABASE_DSN"
```

Цель `lint` запускает golangci-lint закреплённой версии, `statictest`, проверку gofmt, `go mod tidy -diff`,
поиск запрещённых конструкций, `exitcheck` и `godoccheck`. Пути к трём локальным инструментам задают переменные:

```bash
make check STATICTEST=/path/to/statictest EXITCHECK=/path/to/exitcheck GODOCCHECK=/path/to/godoccheck
```

Если `exitcheck` или `godoccheck` под рукой нет, проверку можно пропустить: `EXITCHECK=true` или `GODOCCHECK=true`.

Порядок работы: правка добавляется в индекс через `git add`, затем запускается `make check`, коммит делается только
при зелёном результате. gofmt, `go mod tidy -diff` и поиск по коду смотрят содержимое индекса, то есть ровно то,
что уйдёт в коммит.

Покрытие меряет `covertest` из релиза `go-autotests` v0.13.9, бинарь для Linux. Цель `cover` выгружает содержимое
индекса в `.tmp/cover` и запускает `covertest` в `golang:1.26` дважды: без базы с порогом 70 % и, если задана
`TEST_DATABASE_DSN`, с базой с порогом 80 %. Адрес `127.0.0.1` или `localhost` в строке подключения цель заменяет
на `host.docker.internal`. После прогона каталог `.tmp/cover` удаляется.

```bash
make cover COVERTEST=/path/to/covertest
```

Без `make` те же прогоны выполняются командами `docker`. В Git Bash перед ними нужен `MSYS_NO_PATHCONV=1`, а путь
для `-v` берётся из `pwd -W`, на Linux и macOS вместо него `pwd`:

```bash
rm -rf .tmp/cover && mkdir -p .tmp/cover && git archive HEAD | tar -x -C .tmp/cover
MSYS_NO_PATHCONV=1 docker run --rm -v "$(pwd -W)/.tmp/cover":/src -w /src \
  -v /path/to/covertest:/usr/local/bin/covertest:ro \
  golang:1.26 sh -c "go mod download && covertest -test.v -test.run='^TestCoverage70$'"
MSYS_NO_PATHCONV=1 docker run --rm --add-host=host.docker.internal:host-gateway \
  -e TEST_DATABASE_DSN='postgres://postgres:postgres@host.docker.internal:15432/postgres?sslmode=disable' \
  -v "$(pwd -W)/.tmp/cover":/src -w /src -v /path/to/covertest:/usr/local/bin/covertest:ro \
  golang:1.26 sh -c "go mod download && covertest -test.v -test.run='^TestCoverage80$'"
rm -rf .tmp/cover
```

Покрытие на вершине `develop`: 79,9 % без базы и 91,6 % с базой.

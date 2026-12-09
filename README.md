# TripGo — лабораторная работа 4

Сервис поездок: HTTP и gRPC над одними и теми же сценариями, маршрут в PostgreSQL, запрос координат через Push Service и обмен с брокером. Завершение поездки публикует событие, а команда из брокера создаёт поездку идемпотентно.

## Требования

- Go 1.26.3 или новее, Git, GNU Make.
- Docker и настроенный `tripgoctl` из [course-infra](https://github.com/course-go-autumn-2026/course-infra).
- Для примеров запросов: `curl` и `jq`. Для gRPC удобен `grpcurl`.
- `protoc` нужен только для `make generate`. На Windows его ставят в WSL (`sudo apt install protobuf-compiler`), оттуда же запускают `make`.
- На Windows команды ниже выполняются в терминале WSL. VS Code следует открыть в режиме WSL.

## Запуск

Все команды выполняются из корня репозитория.

```bash
git clone https://github.com/Zvoook/TripGo_Danilov.git
cd TripGo_Danilov
git checkout homework/04
go mod download
tripgoctl cluster start
DOCKER_BUILDKIT=1 tripgoctl environment start
tripgoctl connect
```

`tripgoctl connect` обеспечивает доступ к PostgreSQL. Если команда занимает терминал, оставьте её работать и откройте второй терминал в той же папке.

В `.env` сохраните `DATABASE_URL`, `PUSH_GRPC_ADDR` и `BROKER_BROKERS`, созданные `tripgoctl`: адреса и порты зависят от окружения. HTTP-адрес Push Service больше не читается: гейтвей ходит в тот же сервис по gRPC.

Остальные настройки необязательны. При необходимости переопределите в `.env` значения по умолчанию:

```dotenv
HTTP_ADDR=:8080
HTTP_READ_HEADER_TIMEOUT=5s
HTTP_READ_TIMEOUT=10s
HTTP_WRITE_TIMEOUT=15s
HTTP_IDLE_TIMEOUT=60s
LOG_LEVEL=info
SHUTDOWN_TIMEOUT=10s
DATABASE_MAX_CONNS=10
DATABASE_MIN_CONNS=2
DATABASE_MAX_CONN_LIFETIME=30m
DATABASE_CONNECT_TIMEOUT=5s
DATABASE_QUERY_TIMEOUT=3s
OPERATION_TIMEOUT=10s
```

Затем:

```bash
make migrate
make run
```

`Makefile` читает `.env` и передаёт переменные приложению. При прямом запуске бинарного файла переменные нужно экспортировать самостоятельно. При недоступной БД или неправильной обязательной настройке приложение завершается с ошибкой.

Остановить сервис можно через `Ctrl+C`. Также обрабатывается `SIGTERM`. После остановки сервиса окружение можно остановить командой `tripgoctl environment stop`.

## Переменные окружения

Обязательны `DATABASE_URL`, `PUSH_GRPC_ADDR` и `BROKER_BROKERS`. Для остальных переменных ниже указаны встроенные значения по умолчанию. Пустое значение необязательной переменной также использует значение по умолчанию; неправильное непустое значение приводит к ошибке запуска.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `HTTP_ADDR` | `:8080` | Адрес HTTP-сервера |
| `HTTP_READ_HEADER_TIMEOUT` | `5s` | Время чтения заголовков |
| `HTTP_READ_TIMEOUT` | `10s` | Время чтения запроса |
| `HTTP_WRITE_TIMEOUT` | `15s` | Время записи ответа |
| `HTTP_IDLE_TIMEOUT` | `60s` | Ожидание следующего запроса на соединении |
| `LOG_LEVEL` | `info` | Минимальный уровень JSON-логов |
| `SHUTDOWN_TIMEOUT` | `10s` | Общий бюджет остановки сервиса |
| `DATABASE_URL` | Из `tripgoctl` | Строка подключения к PostgreSQL |
| `DATABASE_MAX_CONNS` | `10` | Максимальное число соединений, больше нуля |
| `DATABASE_MIN_CONNS` | `2` | Минимальное число соединений, от нуля до максимума |
| `DATABASE_MAX_CONN_LIFETIME` | `30m` | Время жизни соединения |
| `DATABASE_CONNECT_TIMEOUT` | `5s` | Таймаут подключения и стартового Ping |
| `DATABASE_QUERY_TIMEOUT` | `3s` | Таймаут одного SQL-запроса и отдельный бюджет отката |
| `OPERATION_TIMEOUT` | `10s` | Общий бюджет создания или завершения поездки, включая транзакцию |
| `GRPC_ADDR` | `:9091` | Адрес gRPC-сервера |
| `PUSH_GRPC_ADDR` | Из `tripgoctl` | Адрес Push Service, обязателен |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Таймаут одного `SendPush` |
| `BROKER_BROKERS` | Из `tripgoctl` | Адреса брокера через запятую, обязательны, пустых элементов быть не должно |
| `BROKER_TIMEOUT` | `5s` | Таймаут публикации в брокер. В списке курса его нет: исходящий вызов без своего таймаута в работе не оставляем |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` | Топик события о завершении |
| `TRIP_COMMANDS_TOPIC` | `trip.commands.v1` | Топик команд на создание |
| `TRIP_COMMANDS_DLQ_TOPIC` | `trip.commands.v1.dlq` | Топик сообщений, которые не удалось обработать |
| `CONSUMER_GROUP` | `trip-service` | Группа консьюмера команд |

`LOG_LEVEL` принимает `debug`, `info`, `warn`, `error`. Длительности должны быть положительными. `.env` и `.tripgo/` исключены из Git. Настройки опроса перечислены ниже.

## HTTP API

| Метод | Путь | Результат |
|---|---|---|
| GET | `/health` | `200`, процесс работает; БД не проверяется |
| GET | `/ready` | `200`, БД доступна; иначе `503` |
| POST | `/api/v1/trips` | Создание поездки, `201` и заголовок `Location` |
| GET | `/api/v1/trips/{tripId}` | Получение поездки, `200` |
| POST | `/api/v1/trips/{tripId}/finish` | Завершение поездки, `200` |
| POST | `/api/v1/trips/{tripId}/positions` | Сохранение координаты активной поездки, `201` |
| GET | `/api/v1/trips/{tripId}/positions` | Маршрут в порядке возрастания `recorded_at`, `200` |

Цена задаётся целым числом рублей и может быть нулевой. Идентификаторы пользователя и водителя — ненулевые UUID. Широта от -90 до 90, долгота от -180 до 180.

Ошибки операций с поездками возвращаются как `application/problem+json`:

- `400 invalid_request` — неправильные входные данные;
- `404 trip_not_found` — поездка не найдена;
- `409 driver_busy` — у водителя уже есть активная поездка;
- `409 trip_completed` — поездка уже завершена;
- `500 internal_error` — внутренняя ошибка без раскрытия SQL и деталей БД.

### Пример запросов

```bash
curl -i http://localhost:8080/health
curl -i http://localhost:8080/ready

RESPONSE=$(curl -sS -X POST http://localhost:8080/api/v1/trips \
  -H 'Content-Type: application/json' \
  -d '{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c","driver_id":"8860b315-ec86-42eb-a17c-7c163d721ff5","start_point":{"latitude":59.9398,"longitude":30.3146},"end_point":{"latitude":59.9290,"longitude":30.3626},"price":1450}')
printf '%s\n' "$RESPONSE" | jq
TRIP_ID=$(printf '%s\n' "$RESPONSE" | jq -r '.id')

curl -i "http://localhost:8080/api/v1/trips/$TRIP_ID"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'Content-Type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.93,\"longitude\":30.33},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"
curl -i "http://localhost:8080/api/v1/trips/$TRIP_ID/positions"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/finish"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/finish"
```

Первое завершение возвращает `200`, повторное — `409 trip_completed`. Если создание вернуло `driver_busy`, завершите прежнюю поездку этого водителя или используйте другой `driver_id`.

## gRPC

Тот же набор операций слушает `GRPC_ADDR`. Контракт — `contracts/proto/trip/v1/trip_service.proto`, пакет `tripgo.trip.v1`.

| Метод | Что делает |
|---|---|
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку |
| `FinishTrip` | Завершить поездку |
| `AddPosition` | Сохранить координату |
| `ListPositions` | Маршрут; необязательные `from`, `to` и `limit` применяются после общего usecase |
| `WatchTripPositions` | Серверный стрим координат одной поездки |

`ListPositions` не дублирует выборку: общий usecase отдаёт весь маршрут, а фильтр по времени и лимиту остаётся в gRPC-хендлере. `limit = 0` означает «без лимита», отрицательный лимит — ошибка валидации. Границы `from` и `to` включительные.

Время в proto — `google.protobuf.Timestamp`, деньги — `int64`, статус — enum с `TRIP_STATUS_UNSPECIFIED = 0`. Сгенерированные типы не выходят из gRPC-слоя.

Маппинг ошибок собран в `internal/grpc/domainerror`:

| Доменная ошибка | gRPC | HTTP |
|---|---|---|
| валидация | `INVALID_ARGUMENT` | `400` |
| `ErrTripNotFound` | `NOT_FOUND` | `404` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | `409` |
| `ErrDriverBusy` | `ALREADY_EXISTS` | `409` |
| прочее | `INTERNAL` | `500` |

На сервере включены interceptor'ы `recover`, логирование и метрики, трассировка через stats handler, health `grpc_health_v1` и reflection. Остановка — `GracefulStop` в общем бюджете `SHUTDOWN_TIMEOUT`, не `Stop`. Если бюджет истёк, соединение обрывается.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"trip_id":"'"$TRIP_ID"'"}' localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

HTTP-ручки не удалялись. Оба транспорта вызывают одни usecase, поэтому поездка, созданная по gRPC, читается по HTTP и наоборот.

### Подписка на координаты

`WatchTripPositions` получает точки по мере сохранения, а не опрашивает список. У одной поездки может быть несколько подписчиков, у каждого свой буфер на 16 точек. Если клиент не успевает и буфер заполнен, закрывается только его поток. Завершение поездки, отключение клиента и остановка сервиса закрывают поток. Отправка точки выполняется в отдельной горутине: это позволяет закрыть поток, даже если `Send` заблокирован медленным клиентом. Одновременно у подписчика выполняется только одна отправка.

## Команды разработки

```bash
go build ./...
go vet ./...
make lint
make test
make generate
make build
```

`make test` запускает unit-тесты с детектором гонок и печатает покрытие. PostgreSQL для них не требуется.

Результаты проверки ЛР4 на реальном окружении и скриншоты Redpanda Console — в [docs/lab4](docs/lab4/README.md).

Для интеграционных тестов поднимите окружение ЛР4 и проверьте адреса через `tripgoctl connect`. Затем примените миграции и запустите тесты:

```bash
make migrate
make test-integration
```

`make test-integration` читает `DATABASE_URL` и `BROKER_BROKERS` из окружения или `.env` и запускает тесты с тегом `integration`. Они проверяют транзакции поездок и координат, выборку устаревших поездок, то, что опоздавшая координата не сдвигает `last_position_at` назад, и создание поездки по команде из реального топика. Команда читается отдельной группой, не `trip-service`, чтобы не забирать партиции у запущенного сервиса. Каждый сценарий создаёт свои данные и удаляет их после проверки.

`make generate` обновляет gomock-моки через `go generate ./...`, создаёт HTTP-типы в `internal/generated/api.gen.go` и gRPC-код в `internal/generated/trip/v1` и `internal/generated/push/v1`. Сгенерированные файлы хранятся в Git и не редактируются вручную. Плагины `protoc-gen-go` и `protoc-gen-go-grpc` закреплены в `go.mod` (`go install tool`). `buf` не используется: текущий `buf` требует Go новее, чем 1.26.3 курса.

`make build` создаёт `bin/trip-service`. Контракт находится в `contracts/openapi/trip-service.openapi.yaml`.

По замечанию ревью в схемах `Trip` и `TripPosition` свойства перечислены в одном объекте вместо `allOf` с несколькими `additionalProperties: false`. Имена, типы и обязательность полей сохранены: исправлена валидация схемы, которая раньше отвергала корректные ответы.

## Миграции

`make migrate` применяет пять миграций: таблицы `trips`, `trip_status_history`, `trip_positions`, частичный индекс для поиска устаревших активных поездок и таблицу `processed_commands`. Миграция координат также добавляет `trips.last_position_at`.

`processed_commands` — inbox. Первичный ключ `command_id`, `trip_id` ссылается на `trips`. Строка пишется в той же транзакции, что и создание поездки. Повторная доставка с тем же `command_id` поездку не создаёт.

`make migrate-down` откатывает одну последнюю миграцию. Откат миграций таблиц удаляет данные: проверять его следует на отдельной тестовой БД или схеме.

## Архитектура

```text
main → container
HTTP  → usecase → domain
gRPC  → usecase → domain
consumer → usecase создания
         ↓ интерфейсы потребителя
репозиторий / менеджер транзакций → PostgreSQL
producer → брокер
```

`internal/container` собирает конкретные реализации. Интерфейсы находятся в `contract.go` пакета-потребителя: хендлер объявляет нужный ему метод usecase, а usecase — методы репозитория и транзакций. Домен не зависит от HTTP, gRPC, базы и OpenTelemetry. Маппинг доменных ошибок для HTTP находится в `internal/http/domainerror`, для gRPC — в `internal/grpc/domainerror`. Состав маршрутов и поля ответов сохранены. Схемы `Trip` и `TripPosition` перечисляют поля в одном объекте, чтобы `additionalProperties: false` корректно проверял объединённый набор полей.

Модель поездки хранится в `internal/domain/trip` и передаётся между слоями. Отдельный `internal/model` не нужен, пока модель домена совпадает с данными, которые использует usecase. Менеджер транзакций лежит в пакете `internal/infra/postgres` рядом с общим выбором SQL-исполнителя. Обёртки в контейнере записывают бизнес-события после успешного завершения usecase.

Менеджер транзакций передаёт транзакцию в контексте. Создание и завершение поездки записывают историю в той же транзакции. При ошибке выполняется откат. Уникальный индекс защищает водителя от двух активных поездок, а `SELECT FOR UPDATE` защищает завершение от параллельной записи.

## Опрос устаревших поездок

```text
сканер → очередь → воркеры → Push Service
```

Сканер на каждом тике читает устаревшие активные поездки порциями по `POSITION_SCAN_BATCH_SIZE`. Следующая порция начинается после пары `(COALESCE(last_position_at, started_at), id)` последней строки предыдущей порции. `OFFSET` не используется. На первом `dropped` обход заканчивается, а следующий тик снова начинает с первой порции. Гистограмма `tripgo.stale_checks.rows_read` учитывает число строк, прочитанных за весь тик, включая строки загруженной порции, которые не успели поставить в очередь.

[План запроса следующей порции](docs/stale-batches-explain.txt) проверен на 40000 поездках. Продолжение использует `trips_active_position_age_idx`; тест на 250 поездках с одинаковым временем проверяет отсутствие пропусков на границах порций.

Очередь хранит задачи в отсортированном срезе под мьютексом. Воркер всегда забирает самую давно молчащую поездку из всех ожидающих, включая остатки предыдущих тиков. При полной очереди более старая поездка вытесняет самую свежую, иначе новая задача отбрасывается. Каждое вытеснение или отказ учитывается как `dropped` с логом уровня `Warn`. Число ожидающих задач ограничено `POSITION_QUEUE_SIZE`; вставка и удаление имеют сложность O(Q), где Q — длина очереди. При стандартной вместимости 100 этот вариант позволяет обойтись простой структурой данных.

Карта текущих задач защищает от повторной постановки, пока предыдущая задача ждёт или выполняется. После коммита координаты ожидающая задача физически удаляется из очереди. Уже начатая отправка дорабатывает с таймаутом. Свободные воркеры ожидают на `sync.Cond`, а при постановке задачи, закрытии очереди или отмене контекста просыпаются. При остановке сервис завершает HTTP-запросы, останавливает gRPC через `GracefulStop`, даёт консьюмеру доработать текущее сообщение, останавливает сканер, закрывает очередь для постановки и даёт воркерам разобрать остаток в пределах общего бюджета. Затем закрываются gRPC-соединение Push Service, клиент брокера и пул БД.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | `30s` | Период сканирования; задаёт паузу между повторными проверками |
| `POSITION_STALE_AFTER` | `60s` | Возраст координаты, после которого поездка считается устаревшей |
| `POSITION_WORKERS` | `4` | Число горутин, отправляющих команды |
| `POSITION_QUEUE_SIZE` | `100` | Вместимость приоритетной очереди |
| `POSITION_SCAN_BATCH_SIZE` | `100` | Размер порции SQL-выборки, положительное целое |
| `PUSH_GRPC_ADDR` | Из `tripgoctl` | Адрес Push Service по gRPC |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Таймаут одного `SendPush` |
| `SHUTDOWN_TIMEOUT` | `10s` | Общий бюджет остановки сервиса |

## Телеметрия

Перед отправкой воркер повторно проверяет в PostgreSQL, что поездка активна и координата по-прежнему устарела. Интервал повторных отправок отсчитывается от начала фактической попытки, даже если задача долго ждала в очереди. Время последних отправок хранится в памяти и очищается по истечении интервала; после перезапуска отсчёт начинается заново. Паника зависимости обрабатывается в пределах задачи, учитывается как ошибка со стеком в логе, а воркер продолжает работу. При истечении бюджета остановки `Shutdown` отменяет фоновые операции и возвращает ошибку, не ожидая бесконечно зависимость, которая игнорирует контекст.

`tripgo.stale_checks{result="dropped"}` учитывает переполнение и вытеснение. `tripgo.position_requests{result}` учитывает результаты `success`, `error` и `cancelled`; отменённые ожидающие задачи учитываются один раз. Гейтвей пушей — один gRPC-клиент на процесс. Таймаут вызова задаётся через `context.WithTimeout`. Код `UNAVAILABLE`, `DEADLINE_EXCEEDED` или `RESOURCE_EXHAUSTED` попадает в текст ошибки, которую воркер пишет в лог один раз, и в метрику `rpc.client.duration` с числовым `rpc.grpc.status_code`. HTTP-реализация гейтвея удалена: интерфейс `RequestPosition` и usecase воркера не менялись.

Выполните `tripgoctl connect` из ветки `homework/04`. Если локальный `.env` сохранился с предыдущей работы, обновите `DATABASE_URL`, `PUSH_GRPC_ADDR`, `BROKER_BROKERS` и `OTEL_EXPORTER_OTLP_ENDPOINT` адресами из этой команды. Для OTel HTTP задайте `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`.

## Брокер

| Топик | Кто пишет | Кто читает | Ключ | Сообщение |
|---|---|---|---|---|
| `trip.events.v1` | сервис при успешном завершении | внешние потребители | `trip_id` | `TripCompletedEvent` |
| `trip.commands.v1` | руками через Redpanda Console | группа `trip-service` | `driver_id` | `CreateTripCommand` |
| `trip.commands.v1.dlq` | сервис, если команду обработать нельзя | человек в Console | тот же, что у исходного сообщения | исходное тело |

Заголовки события: `event_type=trip.completed`, `event_id` (тот же UUID, что в теле) и `content-type: application/json`. Время в JSON — RFC3339 UTC, цена — целое число рублей. Неизвестные поля команды игнорируются.

Ключ команды — `driver_id`, поэтому команды одного водителя попадают в одну партицию и обрабатываются по порядку. Ключ события — `trip_id`: потребителю удобно собирать события одной поездки. Случайный ключ размазал бы команды одного водителя по партициям, и две команды «создать» могли бы выполниться параллельно.

Оффсет коммитится вручную и только после успеха. Повтор того же `command_id` — это не ошибка: поездка не создаётся второй раз, метрика `tripgo.commands.consumed{result="duplicate"}`. Если водитель уже занят другой поездкой, команда новая, и она уезжает в DLQ с причиной `driver_busy`. Проверка inbox стоит до `Create`, иначе повтор упёрся бы в уникальный индекс и тоже уехал в DLQ.

Сообщение, которое не разобралось или не прошло валидацию, тоже уезжает в DLQ. К исходному телу добавляются заголовки `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`. Оффсет после этого коммитится, иначе партиция встанет. Если не удалось записать в DLQ или закоммитить оффсет, партиция возвращается к незавершённому сообщению; после паузы чтение повторяется. Ретраев usecase в этой работе нет. Это упрощение: временный сбой базы тоже уводит валидную команду в DLQ.

Партиции обрабатываются параллельно, внутри партиции — по порядку. Остановка отменяет чтение, но текущее сообщение дорабатывается: его контекст не отменяется вместе с сигналом.

Команды кладутся через Redpanda Console, URL печатает `tripgoctl connect`. Три проверки: валидная команда создаёт поездку; та же команда с тем же `command_id` вторую не создаёт; битое тело оказывается в DLQ и не блокирует следующую. Скриншот DLQ из Console нужен в описании PR, сервис его сам не рисует.

Событие о завершении публикуется после коммита поездки и из HTTP, и из gRPC: оба вызывают одну обёртку. Ошибка брокера пишется логом `Error` и увеличивает `tripgo.events.published{result="error"}`, а клиент всё равно получает успешный ответ. Событие здесь можно потерять: поездка уже `completed`, а запись в топик не прошла или процесс умер между коммитом и успешной публикацией. Это не лечится откатом поездки. Закроет дыру transactional outbox в следующей работе, здесь его нет.

Трассировка идёт W3C TraceContext. gRPC переносит его в metadata. Продюсер открывает спан `publish` с `messaging.destination.name` и кладёт `traceparent` в заголовки. Консьюмер достаёт заголовок и продолжает тот же трейс спаном `consume`, а не начинает новый. В Jaeger по одному `trace_id` видна цепочка до записи в базу. Строка `trace_id` в теле сообщения для этого не используется.

Метрики этой работы, все длительности в секундах с теми же границами, что у HTTP:

| Метрика | Что считает |
|---|---|
| `rpc.server.duration` | входной gRPC, атрибуты `rpc.method` и числовой `rpc.grpc.status_code` |
| `rpc.client.duration` | вызов Push Service |
| `messaging.publish.duration` | публикация события, атрибут `messaging.destination.name` |
| `tripgo.events.published` | `event_type` и `result=ok\|error` |
| `tripgo.commands.consumed` | `result=ok\|duplicate\|dlq` |
| `tripgo.consumer.lag` | сумма отставания по партициям, в сообщениях |

Лаг считается по high watermark последней выборки, без отдельного admin-клиента. После коммита он уменьшается. Остановка брокера не роняет HTTP: клиент брокера при старте не блокируется, консьюмер после ошибки чтения ждёт секунду и пробует снова.

После `make migrate` и `make run` выполните HTTP-запросы из примера выше. В JSON-логе запроса есть `trace_id`. Откройте Jaeger по адресу из `tripgoctl connect` и найдите этот трейс. Внутри HTTP-спана находятся операции PostgreSQL.

В Grafana выберите Prometheus и найдите метрики по префиксам `http_server_request_duration`, `db_client_operation_duration` и `tripgo_trips_`. Бизнес-счётчики растут после успешного коммита. HTTP-метрики используют шаблон маршрута.

Для пула найдите префиксы `tripgo_stale_checks`, `tripgo_position_requests` и `tripgo_positions_saved`. В Jaeger спан `positions.process` связан со сканированием через span link. Внутри `positions.process` виден отдельный вызов Push Service. Полученные команды `REQUEST_POSITION` видны в `tripgoctl environment logs push-service`.

[График метрик пула под нагрузкой](docs/worker-pool-load.png) построен по экспорту OpenTelemetry. В проверке использовались 200 устаревших поездок, очередь на 10 задач, 4 воркера и задержка Push Service 5 секунд при таймауте запроса 1 секунда. Размер очереди и число занятых воркеров ограничены настройками, переполнение учитывается в `dropped`.

Для вывода трассировки и метрик в терминал используйте:

```bash
make run OTEL_TRACES_EXPORTER=console OTEL_METRICS_EXPORTER=console OTEL_METRIC_EXPORT_INTERVAL=1000
```

`make lint` использует golangci-lint v2 и конфигурацию курса с проверкой зависимостей между слоями.

Задания: [ЛР3 — координаты, очередь и worker pool](https://github.com/course-go-autumn-2026/course/blob/main/homework/tasks/03-positions-and-worker-pool/README.md), [ЛР4 — gRPC и события](https://github.com/course-go-autumn-2026/course/blob/main/homework/tasks/04-grpc-and-events/README.md).

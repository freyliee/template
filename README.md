# Лабораторная работа 4

## Запуск

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

## Тесты и проверка кода

```bash
make build
make generate
make lint
make test
make test-integration
```

Интеграционные тесты используют PostgreSQL, Redpanda и Push Service
из поднятого окружения. Перед запуском примените миграции через `make migrate`.

## gRPC-сервис поездок

HTTP и gRPC вызывают одни и те же сценарии. Преобразование protobuf-типов
и ошибок находится в gRPC-слое. Сервер слушает `GRPC_ADDR` и поддерживает
health check и reflection.

| gRPC-метод | Операция |
|---|---|
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку по ID |
| `FinishTrip` | Завершить поездку |
| `AddPosition` | Сохранить координату |
| `ListPositions` | Получить маршрут с необязательными границами времени и лимитом |

| Ошибка | gRPC | HTTP |
|---|---|---|
| Ошибка валидации | `INVALID_ARGUMENT` | 400 |
| `ErrTripNotFound` | `NOT_FOUND` | 404 |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | 409 |
| `ErrDriverBusy` | `ALREADY_EXISTS` | 409 |
| Внутренняя ошибка | `INTERNAL` | 500 |

## Push Service

Воркеры запрашивают координаты через тот же интерфейс `RequestPosition`.
Гейтвей использует одно gRPC-соединение на весь срок работы сервиса.
Для каждого вызова применяется `PUSH_REQUEST_TIMEOUT`. Коды `UNAVAILABLE`,
`DEADLINE_EXCEEDED` и `RESOURCE_EXHAUSTED` различаются в логах и метриках.
Если `PUSH_GRPC_ADDR` пуст и задан `PUSH_HTTP_URL`, используется HTTP-гейтвей.

## События и команды

| Топик | Сообщение | Ключ | Заголовки |
|---|---|---|---|
| `trip.events.v1` | `TripCompletedEvent` | `trip_id` | `event_type`, `event_id`, `content-type: application/json` |
| `trip.commands.v1` | `CreateTripCommand` | `driver_id` | `content-type: application/json` |
| `trip.commands.v1.dlq` | Исходное сообщение | Исходный ключ | Исходные заголовки и `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at` |

Тела событий и команд передаются в JSON. Ключ `driver_id` направляет команды
одного водителя в одну партицию. Внутри партиции команды идут по порядку,
а разные партиции обрабатываются параллельно с ограничением.

Событие публикуется после успешного коммита завершения поездки в PostgreSQL.
Если сервис остановится между коммитом и публикацией или брокер не подтвердит
запись, событие может потеряться. При ошибке публикации сервис пишет Error-лог,
увеличивает `tripgo.events.published{result="error"}` и возвращает успешный
ответ о завершении поездки.

## Конфигурация

| Переменная | По умолчанию |
|---|---|
| `GRPC_ADDR` | `:9091` |
| `PUSH_GRPC_ADDR` | из `.env` |
| `PUSH_REQUEST_TIMEOUT` | `1s` |
| `BROKER_BROKERS` | `localhost:9092` в `.env.example`, адрес лабораторной из `.env` |
| `BROKER_REQUEST_TIMEOUT` | `3s` |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` |
| `TRIP_COMMANDS_TOPIC` | `trip.commands.v1` |
| `TRIP_COMMANDS_DLQ_TOPIC` | `trip.commands.v1.dlq` |
| `CONSUMER_GROUP` | `trip-service` |

При остановке HTTP и gRPC завершают текущие вызовы, consumer дорабатывает
текущее сообщение, затем закрываются фоновые компоненты и соединения.
Общий бюджет остановки задаёт `SHUTDOWN_TIMEOUT`.

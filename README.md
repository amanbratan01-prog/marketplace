# Marketplace

Мини-маркетплейс на Go: REST API, PostgreSQL, Redis, JWT, транзакционные заказы.

## Быстрый старт

```bash
go mod tidy                # создаст go.sum
make up                    # Postgres + Redis
go install github.com/pressly/goose/v3/cmd/goose@latest
make migrate-up            # применить миграции
make run                   # API на :8080
curl localhost:8080/health
```

Всё в Docker: `docker compose up --build`.

## Проверка авторизации

```bash
# регистрация (role: buyer или seller)
curl -X POST localhost:8080/api/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"seller@example.com","password":"password123","role":"seller"}'

# вход: вернёт access_token
curl -X POST localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"seller@example.com","password":"password123"}'

# защищённый эндпоинт
curl localhost:8080/api/v1/me -H "Authorization: Bearer <access_token>"
```

Переменные окружения: `DATABASE_URL`, `JWT_SECRET` (минимум 32 символа), `JWT_TTL` (по умолчанию `24h`), `HTTP_ADDR`.

## Товары

Применить новую миграцию: `make migrate-up`.

| Метод | Путь | Доступ |
|---|---|---|
| GET | `/api/v1/products?q=&min_price=&max_price=&seller_id=&limit=&cursor=` | все |
| GET | `/api/v1/products/{id}` | все |
| POST | `/api/v1/products` | seller |
| PATCH | `/api/v1/products/{id}` | seller, только свой товар |
| DELETE | `/api/v1/products/{id}` | seller, только свой товар (снятие с продажи) |

Цена передаётся в центах (`price_cents`). Пагинация курсорная: в ответе `next_cursor`, его передают в параметр `cursor`.

```bash
curl -X POST localhost:8080/api/v1/products \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"Keyboard","description":"Mechanical","price_cents":4999,"stock":10}'

curl 'localhost:8080/api/v1/products?q=keyboard&limit=10'
```

## Корзина и заказы (только для покупателей)

| Метод | Путь | Что делает |
|---|---|---|
| GET | `/api/v1/cart` | показать корзину с актуальными ценами |
| PUT | `/api/v1/cart/items/{productID}` | положить товар, тело `{"quantity": 2}` |
| DELETE | `/api/v1/cart/items/{productID}` | убрать товар |
| DELETE | `/api/v1/cart` | очистить корзину |
| POST | `/api/v1/orders` | оформить заказ из корзины, **обязателен** заголовок `Idempotency-Key` |
| GET | `/api/v1/orders`, `/api/v1/orders/{id}` | мои заказы |
| POST | `/api/v1/orders/{id}/pay` | имитация оплаты (`created` → `paid`) |
| POST | `/api/v1/orders/{id}/cancel` | отмена неоплаченного заказа |

```bash
curl -X PUT localhost:8080/api/v1/cart/items/$PRODUCT_ID \
  -H "Authorization: Bearer $BUYER_TOKEN" -H 'Content-Type: application/json' \
  -d '{"quantity":2}'

curl -X POST localhost:8080/api/v1/orders \
  -H "Authorization: Bearer $BUYER_TOKEN" -H 'Idempotency-Key: order-001'
# повтор той же команды вернёт тот же заказ (200), а не создаст второй
```

### Как решены гонки и дубли

- **Последний товар.** Оформление идёт в одной транзакции: строки товаров блокируются `SELECT ... FOR UPDATE` (всегда в порядке `id`, поэтому нет взаимных блокировок), остаток проверяется и уменьшается под блокировкой. Из 20 покупателей, берущих последний товар, заказ получит ровно один.
- **Идемпотентность.** Ключ `Idempotency-Key` + `pg_advisory_xact_lock` по паре (покупатель, ключ) выстраивают одинаковые запросы в очередь; второй видит заказ первого и возвращает его. Остаток списывается один раз. Дополнительно в БД стоит `UNIQUE (buyer_id, idempotency_key)`.
- **Оплата и отмена.** Статус заказа проверяется под блокировкой строки заказа, поэтому оплата, ручная отмена и воркер не могут «наложиться» и вернуть остаток дважды.
- **Воркер** каждые 30 секунд отменяет неоплаченные заказы старше `ORDER_PAYMENT_TTL` (по умолчанию 15 минут) и возвращает товары на склад. Каждый заказ в своей транзакции; воркер останавливается вместе с сервером (graceful shutdown).
- В `order_items` хранится цена на момент покупки.

### Тесты

```bash
make test               # быстрые тесты, без БД
make test-integration   # + тесты на настоящем Postgres (гонки, идемпотентность, отмена, воркер)
```

Интеграционные тесты используют отдельную базу `marketplace_test` и запускаются в CI на GitHub Actions.

## Структура

```
cmd/api/            точка входа
internal/http/      роутер (chi), хендлеры, middleware
internal/platform/  конфиг, подключение к БД
migrations/         SQL-миграции (goose)
```

## Roadmap

- [x] Скелет, /health, миграции, CI
- [x] Auth (JWT, роли buyer/seller)
- [x] Товары: CRUD, поиск, cursor-пагинация
- [x] Корзина (Redis) и заказы (транзакции, идемпотентность)
- [x] Воркер отмены неоплаченных заказов
- [x] Интеграционные тесты (гонки, идемпотентность)
- [ ] Swagger, метрики, rate limiting
- [ ] Деплой

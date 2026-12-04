# Order Management System

A small Go REST application for storing orders and calculating the best **total price** for a requested quantity. Built for the Order Management technical assessment. Part 1 is executable; Part 2 is an AWS infrastructure design, not a deployed cloud system.

## Quick start

Requires Go 1.23 or later. No external Go modules, database, AWS credentials or other services are required.

```sh
go run .
```

The service listens on `http://127.0.0.1:8080` by default. Set `HTTP_ADDR` to override the address and `LOG_LEVEL=debug` to enable structured per-request timing logs. The default local binding is intentional: authentication and TLS are not implemented in the standalone application.

```sh
curl -i -X POST http://localhost:8080/v1/orders \
  -H 'Content-Type: application/json' \
  -d '{"orderId":1,"symbol":"JPM","side":"BUY","amount":20,"price":20}'

curl -i -X POST http://localhost:8080/v1/orders \
  -H 'Content-Type: application/json' \
  -d '{"orderId":4,"symbol":"JPM","side":"BUY","amount":10,"price":21}'

curl -i 'http://localhost:8080/v1/prices?symbol=JPM&side=BUY&amount=22'
# 200 OK: {"symbol":"JPM","side":"BUY","amount":22,"totalPrice":442}

curl -i -X DELETE http://localhost:8080/v1/orders/1
# 204 No Content
```

The calculation follows the assessment's convention: BUY uses the lowest price first, SELL the highest. It neither matches nor executes trades and never consumes quantities. IDs are not reused within the process lifetime. Restarting the standalone process clears both orders and used IDs.

| Method | Endpoint | Successful response |
| --- | --- | --- |
| POST | `/v1/orders` | `201 Created` |
| DELETE | `/v1/orders/{orderId}` | `204 No Content` |
| GET | `/v1/prices?symbol=JPM&side=BUY&amount=22` | `200 OK` |

Errors have a consistent JSON `code` and `message`. Duplicate/reused IDs return `409`, missing orders/symbols/sides return `404`, invalid inputs return `400`, and insufficient quantity or overflowing totals return `422`. `/healthz` and `/readyz` are operational endpoints. See [OpenAPI 3.1](openapi.yaml) for the complete business API contract.

## Implementation

```text
HTTP handlers → Order service → In-memory store
                                   ├── active order ID map
                                   ├── deleted ID set
                                   └── symbol map → BUY / SELL augmented AVL trees
```

Each price level aggregates quantities from orders at that price. Each AVL node stores its price, level quantity, subtree quantity, subtree value, height and children. The tree is ordered by ascending price; SELL reverses traversal preference. The quote algorithm skips complete subtrees using their aggregates and visits at most one downward path. Inserts/removals update aggregates and rebalance along the affected path. A single `sync.RWMutex` protects the indexes and trees; reads hold a shared lock and mutations an exclusive lock.

| Operation | Expected tree-node work |
| --- | --- |
| Lookup by ID or symbol | O(1) average map lookup |
| Add / remove | O(log(P + 1)) |
| Calculate price | O(log(P + 1)) |

P is the number of distinct price levels for a symbol and side. Exact `math/big.Int` subtree arithmetic has operand-dependent cost, but prevents overflow in aggregates even when a small requested quote still fits in `int64`. The public API uses signed `int64`; amounts and prices must be positive. The retained deletion set grows with historical IDs, and all local state is limited by available RAM. Finer-grained locks or more compact aggregate arithmetic should be driven by measured contention or memory pressure.

## Unit tests

```sh
go test ./...
```

Unit tests cover pricing examples, BUY/SELL isolation, price-level aggregation, AVL rotations and deletion, exact aggregate arithmetic, randomized tree correctness, order-ID reuse, concurrent store operations, service delegation and HTTP handler behaviour. Handler tests use a stubbed service and do not start a network server.

## Optional Docker run

```sh
docker build -t order-management .
docker run --rm -p 127.0.0.1:8080:8080 order-management
```

Docker packaging is supplied for local execution.

## AWS architecture (Part 2)

![AWS architecture](docs/cloud-architecture.svg)

The production baseline uses a single AWS region with multiple Availability Zones, an internet-facing NLB, EC2 Auto Scaling, DynamoDB for durable writes and fully replicated in-memory pricing views, and S3/SQS for batch ingestion (25 orders per processing batch). DynamoDB Streams supports an optional small cloud demonstration; scalable production fan-out may use native DynamoDB-to-Kinesis integration. OAuth 2.0/JWT and multi-region deployment are future enhancements. The documented cloud path requires reconciliation, readiness, deletion markers and conditional writes. It is intentionally **not** implemented by this standalone executable.

Read the [requirements and design](docs/JPMC_Order_Management_Assumptions.md) for assumptions, data model, architecture, failure scenarios and acceptance criteria. No AWS resources have been created. Cloud p99, durability, recovery and availability still require validation. Do not expose this unauthenticated standalone application to the public internet.

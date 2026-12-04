# Order Management System

**Technical assessment — requirements and proposed design**  
**Status:** Standalone Part 1 implemented with unit tests; Part 2 is a proposed AWS infrastructure design.

## 1. Scope and requirements

The system manages orders for financial instruments and calculates the best **total price** for a requested quantity.

- **Part 1:** Implement a Go REST API with an in-memory order book and unit tests. It must run locally without AWS credentials.
- **Part 2:** Design the AWS infrastructure for persistence, batch ingestion, public API access, availability, scaling, zero-downtime updates and latency. Cloud integration and provisioning are not required for the submission; a single-instance demo is optional.

Trade execution, matching, settlement, partial-fill execution and order updates are out of scope. Price calculation never modifies orders.

### Functional requirements

| Operation | Behaviour |
| --- | --- |
| Add order | Store a new order with a unique numerical ID, symbol, side, amount and unit price. |
| Remove order | Remove an existing order by ID. |
| Calculate price | Return the total price for a quantity using orders of the requested symbol and side. |

Follow the assessment's pricing convention: BUY considers the lowest prices first; SELL considers the highest prices first. Use only the required quantity from each order.

**Example:** JPM BUY has 20 shares at $20 and 10 at $21. Pricing 22 shares returns `20 × 20 + 2 × 21 = 442`. Both orders remain unchanged.

### Assumptions

- Inputs are valid; amount and unit price are positive. Handle malformed HTTP input without extensive validation logic.
- Use signed `int64` for order ID, amount, price and calculated total (a deliberate widening of the sample Java interface). Detect overflow; never return a wrapped value.
- Order IDs are unique and are not reused after deletion. This simplifies retry protection. The cloud design retains deletion markers; the local implementation can retain a set of used IDs.
- Sufficient quantity is assumed for a non-empty side. Defensively return an error if this assumption is violated, rather than returning a partial price.
- There is no predefined business ceiling on orders, symbols or clients; physical resource limits apply.

### Non-functional requirements

| Area | Target |
| --- | --- |
| Performance | Keep pricing state in memory; prioritize price calculations. |
| Workload | Benchmark using 95% pricing requests and 5% mutations; determine sustainable RPS by measurement. |
| Latency | End-to-end p99 ≤ 5 ms per operation, including network latency, under declared test conditions. |
| Correctness | Thread-safe operations, atomic local mutations and coherent pricing reads. |
| Availability | 24/7 service; production design target of 99.99% availability and tolerance of a single instance or AZ failure. |
| Durability | RPO = 0 for acknowledged cloud writes within instance/AZ failure scope. |
| Scaling and deployment | Horizontal scaling and zero downtime during planned production updates. |
| Security | HTTPS for public deployment. OAuth 2.0 + JWT + scope-based authorization can be added for production; not implemented in the assessment. |

The assessment does not specify workload size, client location or a percentile; the workload mix, p99 and availability targets are working assumptions. A 5 ms internet-facing latency target is not a guaranteed outcome. Region-level disaster recovery and numerical RTO are out of scope.

## 2. REST API

The three public operations are defined in [openapi.yaml](../openapi.yaml).

| Method | Endpoint | Success |
| --- | --- | --- |
| POST | `/v1/orders` | `201 Created` |
| DELETE | `/v1/orders/{orderId}` | `204 No Content` |
| GET | `/v1/prices?symbol=JPM&side=BUY&amount=22` | `200 OK` |

Add request and response:

```json
{"orderId": 1, "symbol": "JPM", "side": "BUY", "amount": 20, "price": 20}
```

```json
{"orderId": 1}
```

DELETE has no request or success response body. A pricing response is:

```json
{"symbol": "JPM", "side": "BUY", "amount": 22, "totalPrice": 442}
```

Use `Cache-Control: no-store` for pricing responses. JSON uses numerical `int64` fields; clients must preserve integer precision when consuming the OpenAPI contract. Cloud pricing reads may temporarily be stale; no freshness metadata is returned.

| HTTP status | Condition |
| --- | --- |
| 400 | Invalid request. |
| 404 | Order or symbol does not exist, or requested side is empty. |
| 409 | Duplicate or previously used order ID. |
| 422 | Calculated price overflows `int64`, or a non-empty side cannot fulfil the requested amount. |
| 500 | Unexpected error. |
| 503 | Service temporarily unavailable (e.g. cloud view not ready). |

Errors use `{"code": "ORDER_ALREADY_EXISTS", "message": "Order with ID 1 already exists."}`. Repeated mutations are safe with respect to order state; identical HTTP responses are not guaranteed. No separate REST idempotency keys are required.

## 3. Part 1 — Application design

Use Go, the standard `net/http` server and simple packages. No external framework or database is needed to run Part 1.

```mermaid
flowchart LR
    Client --> API[HTTP handlers]
    API --> Service[Order service]
    Service --> Memory[In-memory order store]
```

### In-memory store

Use native maps for direct lookup and **augmented AVL trees** for price calculation:

| Structure | Purpose |
| --- | --- |
| `map[int64]Order` | Find an active order by ID. |
| `map[string]*OrderBook` | Find an instrument's order book. |
| BUY AVL tree | Aggregate orders by price; lowest price first. |
| SELL AVL tree | Aggregate orders by price; highest price first. |
| Set of previously used IDs | Prevent reuse after deletion. |

Each symbol has up to two trees, created on demand, with one node per distinct price level on each side. Individual orders remain in the ID map so that removal can locate the correct symbol, side, price and quantity.

Each AVL node stores the unit price, total quantity at that price, subtree quantity, subtree monetary value, height and child pointers. Both trees use ascending numerical keys; BUY traverses cheaper subtrees first and SELL traverses more expensive subtrees first.

- Add/remove adjusts the quantity at the relevant price level; remove the node when its quantity reaches zero. Recompute subtree aggregates along the affected path and after AVL rotations.
- Price calculation uses subtree quantities to decide which subtrees can be consumed in full, adding their precomputed monetary values without visiting every price level. Only a boundary price level may be partially used.
- Use exact internal aggregate arithmetic (Go `math/big.Int` initially) for quantities and monetary values, since a whole book can exceed `int64` even when an individual order or requested total fits. Return `422` if the requested total exceeds `int64`. Avoid aliasing mutable aggregate values.

**Example:** JPM BUY has 20 and 15 shares at $20, and 10 shares at $21. The tree contains two price levels: $20 → 35 shares and $21 → 10 shares. Pricing 40 shares returns `35 × 20 + 5 × 21 = 805` without changing the book.

A single `sync.RWMutex` protects the store and all indexes. Mutations hold the write lock; price calculations hold a read lock for a coherent view. Finer-grained locking is a future optimization if contention warrants it.

| Operation | Complexity |
| --- | --- |
| ID / symbol lookup | O(1) average |
| Add or remove | O(log(P + 1)) tree-node work |
| Calculate price | O(log(P + 1)) tree-node work |
| Memory | O(N + Ptotal + U + S) structural space |

Here P is the number of distinct price levels on the relevant side, Ptotal is the total number of price levels, N is the number of active orders, U is the number of deleted IDs retained, and S is the number of retained symbol books. Exact aggregate arithmetic adds operand-size-dependent time and memory overhead. AVL balancing ensures logarithmic tree height; augmentation avoids linear traversal for deep pricing requests. This is the main deliberate optimization for the 95:5 read-heavy workload. Benchmark actual latency and memory usage rather than assuming compliance from complexity alone.

### Project layout

```text
order-management/
├── main.go
├── internal/
│   ├── api/
│   ├── model/
│   ├── service/
│   └── store/
│       └── avl/
├── openapi.yaml
├── docs/
│   ├── JPMC_Order_Management_Assumptions.md
│   ├── cloud-architecture.svg
│   └── cloud-architecture.png
├── Dockerfile
├── go.mod
└── README.md
```

Keep handlers responsible for HTTP parsing and status codes, the service for business operations, and the store for order-book state. Inject dependencies with constructors only where useful. Use `log/slog` and Go’s standard `testing` package for unit tests. Provide simple run instructions and optional Docker packaging.

## 4. Part 2 — AWS infrastructure design

Start with **one AWS region across multiple Availability Zones**. This is the production baseline, not a requirement to provision resources for the assessment. Multi-region deployment is an extension, not necessary to demonstrate the original requirements.

![AWS architecture](cloud-architecture.svg)

| Component | Responsibility |
| --- | --- |
| Internet-facing NLB | HTTPS/TCP ingress and healthy target routing. |
| EC2 Auto Scaling Group | Go application across at least two AZs; private application subnets. |
| DynamoDB | Authoritative order storage, on-demand capacity, conditional writes and Multi-AZ durability. |
| DynamoDB Streams | Native CDC for an optional single-instance cloud demo. |
| Native DynamoDB-to-Kinesis integration | Candidate for production fan-out: each EC2 instance independently consumes all order changes. |
| S3 + SQS | Object-created notifications and asynchronous batch processing; DLQ for repeated failures. |
| CloudWatch | Logs, API latency/error metrics, database throttling and CDC lag. |

For an optional small demo, use a single `t4g.small` (2 vCPUs, 2 GiB RAM). Production sizing is benchmark-driven; the instance's physical memory is not all available to the application. No API Gateway, Redis, Kubernetes, custom scaling controller or multi-region coordinator is required.

### Persistence and data model

DynamoDB fits the key-based operations: no joins or complex database queries are required, and pricing remains entirely in memory.

| Attribute | DynamoDB type | Description |
| --- | --- | --- |
| `orderId` | Number | Partition key, `int64`. |
| `symbol` | String | Instrument identifier. |
| `side` | String | BUY / SELL. |
| `amount` | Number | Positive `int64` quantity. |
| `price` | Number | Positive `int64` unit price. |
| `createdAt` | Number | Server-generated epoch milliseconds (UTC). |
| `status` | String | ACTIVE or DELETED; cloud design only. |

One `Orders` table; no sort key, GSI or LSI is required. Recovery loads the full table and excludes deleted orders. If selective recovery is needed in future, consider a GSI with `(symbol, side)` as partition key and `price` as sort key, or a synthetic `bookKey` for compatibility.

### Read and write paths

- **Add:** Conditional `PutItem` with `attribute_not_exists(orderId)`; return `409` for an existing ID, including deleted IDs.
- **Remove:** Conditional `UpdateItem` changes ACTIVE to DELETED; absent or deleted ID returns `404`. A deletion marker prevents an old request or batch replay from recreating a deleted order. Retain markers for the no-reuse policy.
- **Price:** Read the local in-memory store; no database or external authorization request is needed.

Acknowledge cloud mutations only after durable commit. Pricing views are eventually consistent (CQRS-style), with coherent local calculations. All EC2 instances keep full replicas; scaling adds compute, not order-book capacity.

### Synchronization and recovery

For a single-instance demo, use DynamoDB Streams (`NEW_AND_OLD_IMAGES`). Apply insertions/deletions idempotently using the order ID. For scale-out, direct Streams consumption is limited by simultaneous readers per shard; use a scalable fan-out mechanism, such as native Kinesis integration, so each replica sees every change. Kinesis may deliver duplicates and out-of-order events. With immutable orders and non-reusable IDs, DELETED is terminal: consumers must not reapply an older ACTIVE event after observing DELETED. Retain the necessary deletion state and verify ordering/reconciliation before production use.

A new instance starts CDC consumption, buffers changes while scanning DynamoDB, reconciles the buffered changes and becomes ready only after catching up. A scan is not a point-in-time snapshot. If a consumer falls beyond stream retention (24 hours for DynamoDB Streams), rebuild from the table. Use `/healthz` and `/readyz`; the cloud application rejects business requests with `503` until ready. Test initialization with concurrent writes and deletes.

### Batch ingestion

Upload a JSON array of orders to S3. Native object-created notifications reach SQS. A worker streams the file and processes **at most 25 orders at a time**, using the same conditional add rules as REST. A file can contain multiple batches.

Example: 125 orders are processed in five batches of 25. If three orders fail, retain the other 22 successful writes in that batch.

- Atomicity is per order, not per batch. Skip duplicates, report conflicts and failures, retry transient errors.
- Non-reusable IDs and retained deletion markers prevent batch replay from creating duplicate or previously removed orders. Reporting counts are per attempt; exact-once historical reporting is not required.
- Acknowledge the SQS message after processing finishes; extend visibility for long-running files and use a DLQ on repeated failures.
- Bound concurrency and throttle ingestion to protect the API. No Lambda or Step Functions is needed for the batch worker. `BatchWriteItem` is not suitable because it does not support conditional writes.

### Availability, scaling and deployments

Use an Auto Scaling Group with at least one healthy instance in each of two or more AZs and enough capacity to tolerate an AZ failure. CPU-based target tracking is an initial option; tune using request rate, p99 latency and benchmark results. New instances load their full views before receiving requests. Scale-in drains connections before terminating instances. Memory pressure requires larger instances or a future partitioning design.

For zero-downtime deployments, use rolling EC2 Instance Refresh with readiness checks, connection draining and spare capacity. Keep old instances serving until replacements are ready; roll back if the refresh fails. These are design choices, not implemented or validated production guarantees.

### Performance and security

Measure latency at a declared client location with persistent HTTPS connections; document network conditions. Include network round-trip time in the 5 ms p99 target for each operation. Local reads avoid database calls, but synchronous durable writes and public-internet transit can exceed the budget. Benchmark and report the gap rather than claiming compliance. Use HTTPS and least-privilege infrastructure IAM in production; OAuth 2.0/JWT can be added. Do not expose unauthenticated write endpoints on the public internet for the demo.

## 5. Acceptance criteria and testing

| Area | Expected result |
| --- | --- |
| Add/remove | Valid additions and removals succeed; duplicate/reused IDs return 409; missing removals return 404. |
| Pricing | Assessment examples return 200, 400 and 442 for the corresponding amounts; SELL uses highest price first. |
| Isolation | Other symbols/sides never affect a price; equal-price orders and partial quantities calculate correctly. |
| Errors | Missing symbol/side returns 404; overflow or insufficient quantity returns 422; no partial results. |
| Read-only | Repeated reads do not change state. |
| Concurrency | Concurrent additions of one ID have one winner; concurrent reads/writes preserve indexes and AVL aggregates. |
| Cloud durability/recovery | Acknowledged writes survive instance/AZ failures; a new view reconciles concurrent mutations before readiness. |
| Batch | Maximum 25 records per processing batch; partial success, duplicate safety and no resurrection after deletion. |
| Cloud availability | Scaling, AZ failure and rolling updates keep healthy service available; validate in a representative environment. |
| Performance | Benchmark pricing, writes, concurrency, allocations and end-to-end p99 separately using the agreed workload. |

Part 1 includes unit tests for the AVL tree, store, service and isolated HTTP handlers. Run `go test ./...`. Performance measurement, load testing and cloud failure testing are future validation activities, not deliverables in this submission. Part 2 criteria are design targets only.

## 6. Future enhancements

Introduce only when requirements or measurements justify them:

- Per-book locking or sharding for demonstrated contention; partitioned views for datasets that exceed instance memory.
- Multi-region deployment with Global Accelerator and DynamoDB Global Tables (MREC). Enforce deterministic write ownership for each ID; asynchronous multi-region conditional writes alone do not prevent global duplicate IDs. Cross-region writes may exceed the latency target. Native Kinesis integration can be explored for multi-region auto scaling.
- More detailed batch reporting, versioned events if orders become mutable, OAuth 2.0 and production dashboards.

## 7. Deliverables and review

- This design document, [OpenAPI contract](../openapi.yaml) and [AWS architecture diagram](cloud-architecture.svg).
- Go application, unit tests and [README](../README.md) are included in the source package. Public repository publication is pending.

**Approved design:** augmented AVL trees, non-reusable order IDs, single-region cloud architecture and the implementation boundary described above. The source package contains unit tests only. Performance and cloud latency, availability, recovery and scaling remain validation targets; no cloud resources have been provisioned.

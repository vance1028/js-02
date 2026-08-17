# 额济纳旗运维调度中心 (Ejina Banner Dispatch Center)

A self-contained Go backend that orchestrates battery-cabin inspections, repair
work orders, spare-parts inventory and maintenance scheduling for an energy
storage operations dispatch center. It implements the full business workflow:
nightly inspection rotation, threshold-driven alerting, three-level work-order
escalation, FCFS concurrency control for parts and maintenance windows, and
failure recovery for interrupted inspection uploads and lost dispatch messages.

The service is **standard-library only** (no external Go modules), so it builds
and runs anywhere Go 1.26 is available with no network access for dependencies.

## Highlights

- **Inspection rotation** — nightly plans rotate cabin coverage by cabin number.
- **Threshold alerting** — cabin temperature > 45°C or cell-voltage deviation
  > 0.5% from baseline raises a breach and spawns a graded work order.
- **Work-order state machine** — open → assigned → in_progress → resolved →
  closed, with SLA-driven escalation to the duty supervisor (CC: grid dispatch
  center). Transitions are idempotent so duplicate/re-delivered commands are
  no-ops.
- **Spare parts** — releases that would breach the safety floor are blocked and
  queued; an automatic restock is triggered. Concurrent picks of the same batch
  are serialised first-come-first-served, later arrivals queue.
- **Maintenance scheduling** — outage repairs and black-start drills share one
  calendar and may never overlap; conflicting requests are FCFS-locked, later
  arrivals queue and are promoted when a slot frees.
- **Failure recovery** — inspection uploads that fail (comms interrupted) are
  cached locally and retransmitted by a background worker; lost dispatch
  messages can be re-sent with idempotent downstream effects.
- **Persistence** — thread-safe in-memory store with an optional JSON snapshot
  for restart survival.

## Project layout

```
cmd/dispatch/         entrypoint: config loading, wiring, graceful shutdown
internal/domain/      domain models & state machines (cabin, inspection,
                      work order, schedule, spares, dispatch, clock)
internal/store/       thread-safe persistence + JSON snapshot + retry cache
internal/app/         application services orchestrating the workflow
internal/task/        background workers (escalation, retry, restock)
internal/transport/   HTTP handlers, routing and middleware
config.json           project configuration (overridable via env)
```

## Configuration

`config.json` at the repository root holds defaults. Environment variables
override individual fields:

| Env var                 | Default     | Description                              |
|-------------------------|-------------|------------------------------------------|
| `DISPATCH_CONFIG`       | `config.json` | Path to the config file                |
| `DISPATCH_PORT`         | `48002`     | HTTP listen port                         |
| `DISPATCH_SNAPSHOT`     | _(empty)_   | Path to JSON state snapshot (empty = memory) |
| `DISPATCH_WORKER_INTERVAL` | `5s`     | Background worker tick interval          |

## Run locally

```bash
go run ./cmd/dispatch            # listens on :48002
# or with persistence + custom port
DISPATCH_PORT=48002 DISPATCH_SNAPSHOT=./data/state.json go run ./cmd/dispatch
```

The service seeds four sample cabins and one spare part on first start so it is
immediately usable.

## Main HTTP interfaces

| Method | Path                                         | Purpose                              |
|--------|---------------------------------------------|--------------------------------------|
| GET    | `/api/health`                               | Liveness probe                        |
| POST   | `/api/cabins`                               | Register a battery cabin              |
| GET    | `/api/cabins`                               | List cabins                          |
| POST   | `/api/inspection/plans`                     | Create a nightly rotation plan        |
| POST   | `/api/inspection/plans/{id}/dispatch`       | Dispatch a plan (idempotent)          |
| POST   | `/api/inspection/checkin`                   | Electrician scan-in with readings     |
| GET    | `/api/inspection/plans/{id}/records`        | List inspection records for a plan    |
| GET    | `/api/workorders`                           | List work orders                      |
| POST   | `/api/workorders`                           | Open a work order (idempotent)        |
| POST   | `/api/workorders/{id}/assign`               | Assign + dispatch (idempotent)        |
| POST   | `/api/workorders/{id}/transition`           | Apply a state-machine transition      |
| POST   | `/api/workorders/{id}/resend`               | Re-send a lost dispatch message       |
| POST   | `/api/spares`                               | Register a spare part                 |
| GET    | `/api/spares`                               | List parts                            |
| POST   | `/api/spares/request`                       | Request parts (FCFS, safety-floor)    |
| POST   | `/api/spares/restock`                       | Trigger a restock order               |
| POST   | `/api/schedule/windows`                     | Lock a maintenance window (FCFS)      |
| GET    | `/api/schedule/windows`                     | List windows                          |
| POST   | `/api/schedule/windows/{id}/release`        | Release a held window                 |
| POST   | `/api/schedule/windows/{id}/start`          | Start a locked window                 |
| POST   | `/api/schedule/windows/{id}/finish`         | Finish an active window               |
| GET    | `/api/notifications`                        | Audit notifications (escalations etc.)|

### Example: abnormal check-in raising a critical work order

```bash
curl -s localhost:48002/api/cabins -d '{"number":1,"name":"CAB-1","baseline_voltage":3.2}'
curl -s localhost:48002/api/inspection/plans -d '{"night":0}'
curl -s localhost:48002/api/inspection/plans/<plan_id>/dispatch -d '{"key":"k1"}'
curl -s localhost:48002/api/inspection/checkin \
  -d '{"plan_id":"<plan_id>","cabin_id":"<cabin_id>","electrician_id":"e1","record_id":"r1","temperature_c":50,"cell_voltage":3.2,"internal_resistance":1.5}'
```

A temperature of 50°C (> 45°C) raises a `temperature` breach and creates a
critical work order; a cell voltage deviating > 0.5% from baseline raises a
high-urgency work order.

## Test

```bash
go test -timeout=120s -count=1 ./...
```

Tests cover normal paths, error paths, state transitions, concurrency/cancellation
and failure recovery (escalation, inspection retransmission, restock fulfilment)
without any running external service.

## Docker

The Dockerfile is a two-stage, multi-arch build: a `golang:1.26` builder and a
`scratch` runtime containing only the binary and `config.json`, exposing port
48002.

```bash
# Build
docker build -t ejina-dispatch .

# Run, mapping the service port
docker run --rm -p 48002:48002 ejina-dispatch

# Multi-arch build for amd64 and arm64
docker buildx build --platform linux/amd64,linux/arm64 -t ejina-dispatch .

# Run with persistence via a mounted volume
docker run --rm -p 48002:48002 \
  -v "$PWD/data:/data" \
  -e DISPATCH_SNAPSHOT=/data/state.json \
  ejina-dispatch
```

## Design notes

- **Concurrency boundaries** live in the application services (`PartsService`,
  `ScheduleService`), each guarded by a dedicated mutex so the read-check-write
  sequence is atomic and first-come-first-served.
- **Idempotency** is provided by the work-order state machine (re-asserting the
  current status is a no-op) and by idempotency keys on dispatch and work-order
  creation.
- **Failure recovery** uses a durable pending-commit cache in the store: a failed
  inspection upload is cached and replayed by the retry worker; replays upsert by
  record/work-order IDs so they never duplicate state.

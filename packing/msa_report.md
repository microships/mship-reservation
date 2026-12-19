# mship-reservation · Assembly report

Version `0.1.0` · MSA `0.2.0` · Format 2 · Default `local`

**9 entries** · **8 exits** · **10 adapters** · **3 environments**

Generated from [public declarations](../.mship/configs/). Runtime overrides and service availability are outside this report.

## 1. Systemic view

![mship-reservation MSN schematic](msn_design.svg)

[MSN source](../.mship/msn/mship-reservation.msn) · [Open SVG](msn_design.svg) · [Download PNG](msn_design.png)

MSN `2.1.0` · 159 traces · 9 walks · 9 flows

The root pins match the declared entry and exit keys.

### Design scenarios

Each walk describes a possible path. Exit visits follow traversal order and may repeat. Flows model demand.

| Walk | First hop starts at | Exit visits | Label |
| --- | --- | --- | --- |
| `propose` | `propose` | `commandReader`, `serviceCatalog`, `coordinator`, `coordinator`, `writer` | `Propose one slot` |
| `confirm` | `confirm` | `coordinator`, `commandReader`, `coordinator`, `writer` | `Confirm and enqueue` |
| `reject` | `reject` | `coordinator`, `commandReader`, `coordinator`, `writer` | `Reject before expiry` |
| `cancel` | `cancel` | `coordinator`, `commandReader`, `coordinator`, `writer` | `Cancel before start` |
| `expire` | `expire` | `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Expire a proposal` |
| `finish` | `finish` | `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Complete a service` |
| `reconcile` | `reconcile` | `outbox`, `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer`, `outbox`, `notifier`, `outbox` | `Invalidate one conflict` |
| `availability` | `availability` | `availabilityReader` | `List calendar gaps` |
| `reservations` | `reservations` | `reservationsReader` | `List reservations` |

**Flows** · `propose`, `confirm`, `reject`, `cancel`, `expire`, `finish`, `reconcile`, `availability`, `reservations`

## 2. Entry layer

| Entry | Contract | Transport | Route | Arguments | Browser | Description |
| --- | --- | --- | --- | --- | --- | --- |
| `availability` | `Availability` | `http` | `GET /v1/timelines/{timeline_id}/availability` | — | false | Display calendar gaps. The snapshot may lag. |
| `cancel` | `Cancel` | `http` | `POST /v1/reservations/{reservation_id}/cancel` | JSON `actor_id` | false | Cancel as a participant within the allowed window. |
| `confirm` | `Confirm` | `http` | `POST /v1/reservations/{reservation_id}/confirm` | JSON `actor_id` | false | Confirm a proposal and record occupancy atomically. |
| `expire` | `Expire` | `inProcess` | — | — | — | Maintenance only. Expire a pending proposal at its deadline. |
| `finish` | `Finish` | `inProcess` | — | — | — | Maintenance only. Complete a confirmation after the service ends. |
| `propose` | `Propose` | `http` | `POST /v1/timelines/{timeline_id}/proposals` | JSON `actor_id`, `service_id`, `start_at` | false | Create a proposal without occupying time. |
| `reconcile` | `Reconcile` | `inProcess` | — | — | — | Maintenance only. Apply a trusted confirmation event. |
| `reject` | `Reject` | `http` | `POST /v1/reservations/{reservation_id}/reject` | JSON `actor_id` | false | Reject a pending proposal as its offerer. |
| `reservations` | `Reservations` | `http` | `GET /v1/timelines/{timeline_id}/reservations` | — | false | List proposals, reservations and history. The snapshot may lag. |

Braces in HTTP paths mark arguments. Other transports show a route only when all plugs share the same public method and path. See [plugs](#5-plugs) for environment details.

## 3. Exits layer

| Exit | Contract | Operations | Description |
| --- | --- | --- | --- |
| `availabilityReader` | `Reader` | `snapshot` | Calendar display only. A stale committed snapshot is acceptable. |
| `commandReader` | `CommandReader` | `timeline`, `reservation`, `candidates`, `snapshot` | Authoritative reads for command planning and reconciliation. |
| `coordinator` | `Coordinator` | `acquireReservation`, `acquireInterval` | Coordinate conflicting commands across participating writers. |
| `notifier` | `Notifier` | `notify` | Optional notification delivery, deduplicated by event ID. |
| `outbox` | `Outbox` | `next`, `ack` | Deliver events from the same store as the writer. |
| `reservationsReader` | `Reader` | `snapshot` | Reservations and history. A stale committed snapshot is acceptable. |
| `serviceCatalog` | `ServiceCatalog` | `lookup` | Look up the selected service for an offerer. |
| `writer` | `Writer` | `transact` | Primary transaction with authoritative reads, availability checks, writes and atomic events. |

## 4. Adapters

| Adapter | Direction | Transport | Contracts | Parameters |
| --- | --- | --- | --- | --- |
| `discard` | `exit` | — | `Notifier` | — |
| `goMethods` | `entry` | `inProcess` | `Expire`, `Finish`, `Reconcile` | — |
| `hostCatalog` | `exit` | — | `ServiceCatalog` | — |
| `httpServer` | `entry` | `http` | `Propose`, `Confirm`, `Reject`, `Cancel`, `Availability`, `Reservations` | `origin string` |
| `localCoordinator` | `exit` | — | `Coordinator` | — |
| `main` | `exit` | — | `Writer`, `CommandReader`, `Reader`, `Outbox` | `dsn secret` |
| `mockCatalog` | `exit` | — | `ServiceCatalog` | — |
| `replica` | `exit` | — | `Reader` | `dsn secret` |
| `sharedCoordinator` | `exit` | — | `Coordinator` | — |
| `sqliteMain` | `exit` | — | `Writer`, `CommandReader`, `Reader`, `Outbox` | `path string` |

## 5. Plugs

Public references stay unresolved. Private parameters are redacted.

| Port | [`local`](../.mship/configs/plugs/local.toml) | [`stage`](../.mship/configs/plugs/stage.toml) | [`prod`](../.mship/configs/plugs/prod.toml) |
| --- | --- | --- | --- |
| `entry.availability` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.cancel` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.confirm` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.expire` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.finish` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.propose` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.reconcile` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.reject` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.reservations` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `exit.availabilityReader` | **`sqliteMain`**<br>`path=data/reservation.db` | **`main`**<br>`dsn=redacted` | **`replica`**<br>`dsn=redacted` |
| `exit.commandReader` | **`sqliteMain`**<br>`path=data/reservation.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.coordinator` | **`localCoordinator`** | **`sharedCoordinator`** | **`sharedCoordinator`** |
| `exit.notifier` | **`discard`** | **`discard`** | **`discard`** |
| `exit.outbox` | **`sqliteMain`**<br>`path=data/reservation.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.reservationsReader` | **`sqliteMain`**<br>`path=data/reservation.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.serviceCatalog` | **`mockCatalog`** | **`hostCatalog`** | **`hostCatalog`** |
| `exit.writer` | **`sqliteMain`**<br>`path=data/reservation.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |

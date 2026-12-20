# mship-reservation · Assembly report

Version `0.2.0` · MSA `0.4.0` · Format 3 · Default `local`

**13 entries** · **10 exits** · **11 adapters** · **3 environments**

[Metrics](meta.toml) · [Components](docs/component-diagram.md) · [Data](docs/data-diagram.md) · [Flows](docs/flow-diagram.md)

| Area | I/O pins | Adapters |
| --- | --- | --- |
| Entry | 13 | 2 |
| Exit | 10 | 9 |

**Core** · 58 components · Connections 56 · Interconnectivity 0.016939

## 1. Systemic view

![mship-reservation MSN schematic](msn_design.svg)

[MSN source](msn_design.msn) · [Open SVG](msn_design.svg) · [Download PNG](msn_design.png)

MSN `2.1.0` · 221 traces · 13 walks · 13 flows

The root pins match the declared entry and exit keys.

### Design scenarios

Each walk describes a possible path. Exit visits follow traversal order and may repeat. Flows model demand.

| Walk | First hop starts at | Exit visits | Label |
| --- | --- | --- | --- |
| `propose` | `propose` | `tokenVerifier`, `directory`, `commandReader`, `serviceCatalog`, `coordinator`, `coordinator`, `writer` | `Propose one slot` |
| `confirm` | `confirm` | `tokenVerifier`, `directory`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Confirm and enqueue` |
| `reject` | `reject` | `tokenVerifier`, `directory`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Reject before expiry` |
| `cancel` | `cancel` | `tokenVerifier`, `directory`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Cancel before start` |
| `expire` | `expire` | `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Expire a proposal` |
| `finish` | `finish` | `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer` | `Complete a service` |
| `reconcile` | `reconcile` | `outbox`, `commandReader`, `coordinator`, `commandReader`, `coordinator`, `writer`, `outbox`, `notifier`, `outbox` | `Invalidate one conflict` |
| `availability` | `availability` | `tokenVerifier`, `directory`, `availabilityReader` | `List calendar gaps` |
| `reservations` | `reservations` | `tokenVerifier`, `directory`, `reservationsReader` | `List reservations` |
| `createUser` | `createUser` | `tokenVerifier`, `directory` | `Register one verified identity` |
| `becomeOfferer` | `becomeOfferer` | `tokenVerifier`, `directory`, `directory` | `Add the offerer role` |
| `publishTimeline` | `publishTimeline` | `tokenVerifier`, `directory`, `directory` | `Publish one timeline` |
| `listTimelines` | `listTimelines` | `tokenVerifier`, `directory`, `directory` | `List published timelines` |

**Flows** · `propose`, `confirm`, `reject`, `cancel`, `expire`, `finish`, `reconcile`, `availability`, `reservations`, `createUser`, `becomeOfferer`, `publishTimeline`, `listTimelines`

## 2. Entry layer

| Entry | Contract | Transport | Route | Arguments | Browser | Description |
| --- | --- | --- | --- | --- | --- | --- |
| `availability` | `Availability` | `http` | `GET /v1/timelines/{timeline_id}/availability` | — | false | Display calendar gaps. The snapshot may lag. |
| `becomeOfferer` | `BecomeOfferer` | `http` | `POST /v1/users/me/offerer` | — | false | Add the offerer role to the caller and retain reserver. |
| `cancel` | `Cancel` | `http` | `POST /v1/reservations/{reservation_id}/cancel` | — | false | Cancel as a participant within the allowed window. |
| `confirm` | `Confirm` | `http` | `POST /v1/reservations/{reservation_id}/confirm` | — | false | Confirm a proposal and record occupancy atomically. |
| `createUser` | `CreateUser` | `http` | `POST /v1/users` | — | false | Register the verified identity once as a reserver, or return its existing membership. |
| `expire` | `Expire` | `inProcess` | — | — | — | Maintenance only. Expire a pending proposal at its deadline. |
| `finish` | `Finish` | `inProcess` | — | — | — | Maintenance only. Complete a confirmation after the service ends. |
| `listTimelines` | `ListTimelines` | `http` | `GET /v1/timelines` | — | false | List published timelines for a registered user. |
| `propose` | `Propose` | `http` | `POST /v1/timelines/{timeline_id}/proposals` | JSON `service_id`, `start_at` | false | Create a proposal without occupying time. |
| `publishTimeline` | `PublishTimeline` | `http` | `POST /v1/timelines` | JSON `start_at`, `end_at`, `separation` | false | Publish the caller&#39;s single immutable timeline as an offerer. |
| `reconcile` | `Reconcile` | `inProcess` | — | — | — | Maintenance only. Apply a trusted confirmation event. |
| `reject` | `Reject` | `http` | `POST /v1/reservations/{reservation_id}/reject` | — | false | Reject a pending proposal as its offerer. |
| `reservations` | `Reservations` | `http` | `GET /v1/timelines/{timeline_id}/reservations` | — | false | Show the owner all history and other users only their own rows. |

Braces in HTTP paths mark arguments. Other transports show a route only when all plugs share the same public method and path. See [plugs](#5-plugs) for environment details.

## 3. Exits layer

| Exit | Contract | Operations | Description |
| --- | --- | --- | --- |
| `availabilityReader` | `Reader` | `snapshot` | Calendar display only. A stale committed snapshot is acceptable. |
| `commandReader` | `CommandReader` | `timeline`, `reservation`, `candidates`, `snapshot` | Authoritative reads for command planning and reconciliation. |
| `coordinator` | `Coordinator` | `acquireReservation`, `acquireInterval` | Coordinate conflicting commands across participating writers. |
| `directory` | `Directory` | `register`, `user`, `grantOfferer`, `publish`, `timelines` | Authoritative users, role grants and published timelines. |
| `notifier` | `Notifier` | `notify` | Optional notification delivery, deduplicated by event ID. |
| `outbox` | `Outbox` | `next`, `ack` | Deliver events from the same store as the writer. |
| `reservationsReader` | `Reader` | `snapshot` | Reservations and history. A stale committed snapshot is acceptable. |
| `serviceCatalog` | `ServiceCatalog` | `lookup` | Look up the selected service for an offerer. |
| `tokenVerifier` | `TokenVerifier` | `verify` | Verify access tokens at the HTTP boundary with public keys from the configured issuer. |
| `writer` | `Writer` | `transact` | Primary transaction with authoritative reads, availability checks, writes and atomic events. |

## 4. Adapters

| Adapter | Direction | Transport | Contracts | Parameters |
| --- | --- | --- | --- | --- |
| `goMethods` | `entry` | `inProcess` | `Expire`, `Finish`, `Reconcile` | — |
| `httpServer` | `entry` | `http` | `CreateUser`, `BecomeOfferer`, `PublishTimeline`, `ListTimelines`, `Propose`, `Confirm`, `Reject`, `Cancel`, `Availability`, `Reservations` | `origin string` |
| `authJWKS` | `exit` | — | `TokenVerifier` | `audience string`, `issuer string` |
| `discard` | `exit` | — | `Notifier` | — |
| `hostCatalog` | `exit` | — | `ServiceCatalog` | — |
| `localCoordinator` | `exit` | — | `Coordinator` | — |
| `main` | `exit` | — | `Writer`, `CommandReader`, `Reader`, `Outbox`, `Directory` | `dsn secret` |
| `mockCatalog` | `exit` | — | `ServiceCatalog` | — |
| `replica` | `exit` | — | `Reader` | `dsn secret` |
| `sharedCoordinator` | `exit` | — | `Coordinator` | — |
| `sqliteMain` | `exit` | — | `Writer`, `CommandReader`, `Reader`, `Outbox`, `Directory` | `path string` |

## 5. Plugs

Public references stay unresolved. Private parameters are redacted.

| Port | `local` | `stage` | `production` |
| --- | --- | --- | --- |
| `entry.availability` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.becomeOfferer` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.cancel` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.confirm` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.createUser` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.expire` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.finish` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.listTimelines` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.propose` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.publishTimeline` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.reconcile` | **`goMethods`** | **`goMethods`** | **`goMethods`** |
| `entry.reject` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `entry.reservations` | **`httpServer`**<br>`origin=http://127.0.0.1:8083` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` | **`httpServer`**<br>`origin=$RESERVATION_ORIGIN` |
| `exit.availabilityReader` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`replica`**<br>`dsn=redacted` |
| `exit.commandReader` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.coordinator` | **`localCoordinator`** | **`sharedCoordinator`** | **`sharedCoordinator`** |
| `exit.directory` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.notifier` | **`discard`** | **`discard`** | **`discard`** |
| `exit.outbox` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.reservationsReader` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |
| `exit.serviceCatalog` | **`mockCatalog`** | **`hostCatalog`** | **`hostCatalog`** |
| `exit.tokenVerifier` | **`authJWKS`**<br>`audience=mship-auth-local`<br>`issuer=http://127.0.0.1:8082` | **`authJWKS`**<br>`audience=$AUTH_AUDIENCE`<br>`issuer=$AUTH_ISSUER` | **`authJWKS`**<br>`audience=$AUTH_AUDIENCE`<br>`issuer=$AUTH_ISSUER` |
| `exit.writer` | **`sqliteMain`**<br>`path=data/reservation-users.db` | **`main`**<br>`dsn=redacted` | **`main`**<br>`dsn=redacted` |

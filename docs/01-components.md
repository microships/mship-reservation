# C · Component diagram

[Design index](../README.md) · [D · Data](02-data.md) · [F · Flows](03-flows.md)

$$
m=(I,C,O)
$$

The arrows follow the initiator of an interaction. Solid lines show required calls. The dotted line marks optional notification delivery. A response travels back on the same exchange.

```mermaid
flowchart LR
  subgraph I["IN · entry adapters"]
    cmd["HTTP commands<br/>Propose · Confirm<br/>Reject · Cancel"]
    tick["Internal worker<br/>Expire · Finish<br/>Reconcile"]
    query["HTTP queries<br/>Calendar · History"]
  end
  subgraph C["CORE · temporal allocation"]
    prepare["Prepare request<br/>STC · Roles · Snapshot"]
    mutate["Decide changes<br/>Deadlines · State"]
    guard["Coordinate changes<br/>Footprint · Revision"]
    view["Build calendar<br/>Occupancy · Spacing"]
    deliver["Process events<br/>Reconcile · Notify"]
  end
  subgraph O["OUT · exit ports"]
    catalog["serviceCatalog"]
    lock["coordinator"]
    ar["availabilityReader"]
    hr["reservationsReader"]
    cr["commandReader"]
    w["writer"]
    events["outbox"]
    notify["notifier · optional"]
  end
  cmd --> prepare
  prepare --> catalog
  prepare --> guard
  tick --> guard
  guard --> lock
  guard --> cr
  guard --> mutate
  mutate --> w
  tick --> deliver
  deliver --> events
  deliver --> guard
  deliver -.-> notify
  query --> view
  view --> ar
  view --> hr
  classDef input fill:#d9eaff,stroke:#4372a5,color:#132e52
  classDef domain fill:#e3f5eb,stroke:#327b62,color:#103d2e
  classDef output fill:#fff0da,stroke:#b67635,color:#583315
  class cmd,tick,query input
  class prepare,guard,mutate,view,deliver domain
  class catalog,lock,cr,ar,hr,w,events,notify output
  style I fill:transparent,stroke:#4372a5
  style C fill:transparent,stroke:#327b62
  style O fill:transparent,stroke:#b67635
```

[Commands](../internal/core/app/commands.go) handles mutations and maintenance. The [transaction code](../internal/core/app/transaction.go) coordinates acquisitions, authoritative reads and persistence. [Queries](../internal/core/app/queries.go) receives a separate reader for each query. The domain takes values, including the authoritative time, and performs no I/O. The [HTTP adapter](../internal/entry/httpapi/http.go) accepts six routes and delegates to the command and query interfaces. Only the [internal worker](../internal/entry/maintenance.go) starts expiry, completion and reconciliation. The [SQLite adapter](../internal/exit/sqlite/) implements the storage contracts. Local notification delivery uses a discard sink.

The consumer owns the interface. [Core ports](../internal/core/ports/ports.go) define the operations needed for each flow. The [host](../cmd/reservation/local.go) injects implementations at startup. HTTP and SQL types stay in their adapters.

The host reads the selected [engine settings](../.mship/env/) from `.mship/env/<env>.env` once per deployment. It supplies a value of type `core.STC` to `app.Commands` alongside the ID generator and preliminary clock. This configuration requires no runtime port or credential. Time can advance while a command waits. Only the clock sampled by `Tx.Decide` determines the committed transition.

## Who decides?

| Exit | Go interface | Required consistency |
| --- | --- | --- |
| `commandReader` | `ports.Reader` | Primary. Reads state for lock planning and reconciliation. |
| `writer` | `ports.Writer` | Primary. Includes authoritative reads inside the transaction. |
| `availabilityReader` | `ports.Reader` | Committed calendar snapshot. Lag is acceptable. |
| `reservationsReader` | `ports.Reader` | Committed list and history. Lag is acceptable. |

The assembly contract `CommandReader` requires primary consistency. The catalog permits only the two main adapters for that contract. All three reader exits use the same Go interface. The binding determines the connection.

A green slot in the UI is advisory. Acquiring an interval does not refresh a replica. After acquisition, the command re-reads state through the primary transaction (`Tx`), obtains occupancy and confirmation history through `Tx.Availability`, then commits the state and any events together.

| Operation | Source | Result |
| --- | --- | --- |
| `Queries.Availability` | `Reader.Snapshot` | Calendar gaps for display, possibly stale |
| `Tx.Availability` | Primary under the acquired footprint | Conflicting occupancy for admission, plus relevant confirmation history for approval |

The primary query must include every conflicting occupancy, including separation conflicts without physical overlap. A proposal deadline applies only to the pending state. Filtering confirmed rows by `expires_at` would incorrectly release the slot before service starts.

### Adapter selection

| Exit | [Local](../.mship/configs/plugs/local.toml) | [Stage](../.mship/configs/plugs/stage.toml) | [Prod](../.mship/configs/plugs/prod.toml) |
| --- | --- | --- | --- |
| `writer` | sqliteMain | main | main |
| `commandReader` | sqliteMain | main | main |
| `availabilityReader` | sqliteMain | main | replica |
| `reservationsReader` | sqliteMain | main | main |
| `outbox` | sqliteMain | main | main |
| `coordinator` | localCoordinator | sharedCoordinator | sharedCoordinator |
| `serviceCatalog` | mockCatalog | hostCatalog | hostCatalog |
| `notifier` | discard | discard | discard |

```mermaid
flowchart LR
    subgraph Local
      LW["writer · outbox"] --> DB[("sqliteMain")]
      LRd["All three reader exits"] --> DB
    end
    subgraph Prod
      W["writer · outbox"] --> P[("main")]
      C["commandReader"] --> P
      H["reservationsReader"] --> P
      P -. replicate commits .-> S[("replica")]
      R["availabilityReader"] --> S
    end
```

Local uses one shared file at `data/reservation.db`. The network profiles use a host-supplied `MAIN_DSN`. The prod calendar also uses `REPLICA_DSN`. To move history to the reader pool, change only the `exit.reservationsReader` binding to match the adapter and DSN reference on `exit.availabilityReader`. The host must supply working adapters before deployment. Current tests simulate these connections.

The host resolves callers into trusted local users. A user can have both capabilities. External identity, listing and payment may surround this component. None is required for allocation. A catalog lookup is required to propose a service. Confirmation uses the stored snapshot even if that service later changes.

The coordinator protects a command in flight. Occupancy survives its release. A local mutex cannot protect another process. A future multi-writer adapter must serialize conflicting commits across all instances, including inserts into previously empty ranges.

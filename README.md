# Reservation · M chip

Reservation allocates time on an offerer's timeline. Several people can propose the same slot. Only a successful confirmation occupies it. A service supplies the duration. A catalog price never triggers payment.

## Design

[![Reservation schematic showing nine entries, the reservation lifecycle and snapshot queries, and eight exits](.mship/msn/mship-reservation.svg)](.mship/msn/mship-reservation.svg)

[Assembly report](packing/msa_report.md) · [Full SVG](packing/msn_design.svg) · [High-resolution PNG](packing/msn_design.png) · [MSN 2.1.0 source](.mship/msn/mship-reservation.msn)

Follow `confirm` from **ENTRY** into **CORE**. The command claims the reservation ID, reads the current record and locks the interval. The transaction rechecks availability before saving the confirmation and its event together. On the **EXIT** side, the dotted trace shows when the event becomes available to the worker. Follow `reconcile` to see how an older conflicting proposal is invalidated.

The lower two paths read snapshots for display. In the [local assembly](.mship/configs/plugs/local.toml), both readers share the writer's SQLite file. Each of the six HTTP and three internal entries has a `walk` for one successful example and a `flow` for its dependencies. Currents illustrate unit demand. The static view hides packets and rates.

<details>
<summary>Render with MUS and regenerate the assembly report with MUA</summary>

Run from the project root with MUS, MUA and librsvg's `rsvg-convert` on your PATH. MUS renders the schematic. MUA packages the supplied SVG, creates the PNG and compares the design with the public declarations across local, stage and prod.

~~~sh
file=.mship/msn/mship-reservation
mus vet "$file.msn"
mus static "$file.msn" --theme blueprint --board clean --no-rates --no-packets -o "$file.svg"
mua packing run
~~~

</details>

| View | Question | Start here |
| --- | --- | --- |
| C · Components | Which port can decide whether a slot is free? | [Boundaries and consistency](docs/01-components.md) |
| D · Data | What survives a catalog change or a cancellation? | [Entities, snapshots and interval algebra](docs/02-data.md) |
| F · Flows | What happens when two people try to confirm at once? | [State machine, acquisition and reconciliation](docs/03-flows.md) |

Start with the C diagram and follow a confirmation through D and F. Each document uses Mermaid and LaTeX. The design follows the IN, CORE and OUT vocabulary of [MSP 0.1.2](https://github.com/microships/msp/tree/v0.1.2). The project manifest targets [MSA 0.2.0](https://assembly.microships.org/msa/).

## Run locally

From the repository root, with Go 1.26.12 or later and MUA installed, run

~~~sh
mua run --env local
~~~

Alternatively run `MSA_ENV=local go run ./cmd/reservation`. The HTTP listener binds to `127.0.0.1:8083`. The first start seeds the `demo` timeline for one year from midnight UTC. The SQLite file at `data/reservation.db` survives restarts.

**Local identities are simulated.** The demo accepts `owner` as the offerer and `alice` and `bob` as reservers. Anyone with local access can select these identities. The local service rejects stage, prod and non-loopback listeners. The mock catalog offers a one-hour `consultation`.

### Try a reservation

Run these commands in a second terminal. The example selects a time 72 hours ahead, which satisfies the default 48-hour minimum. Confirmation and cancellation use the proposal ID returned by the server.

~~~sh
export MSA_ENV=local
START=$(python3 -c 'from datetime import datetime, timedelta, timezone; print((datetime.now(timezone.utc)+timedelta(hours=72)).isoformat(timespec="seconds"))')
mua call availability timeline_id=demo
PROPOSAL=$(mua call propose timeline_id=demo actor_id=alice service_id=consultation start_at="$START")
ID=$(printf '%s' "$PROPOSAL" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
mua call confirm reservation_id="$ID" actor_id=owner
mua call reservations timeline_id=demo
mua call cancel reservation_id="$ID" actor_id=alice
~~~

The same proposal can be created with curl using a free start time.

~~~sh
curl -i http://127.0.0.1:8083/v1/timelines/demo/proposals \
  -H 'Content-Type: application/json' \
  -d "{\"actor_id\":\"alice\",\"service_id\":\"consultation\",\"start_at\":\"$START\"}"
~~~

| Entry | HTTP route | Required JSON fields |
| --- | --- | --- |
| `propose` | POST `/v1/timelines/{timeline_id}/proposals` | `actor_id`, `service_id`, `start_at` (RFC 3339) |
| `confirm` | POST `/v1/reservations/{reservation_id}/confirm` | `actor_id` |
| `reject` | POST `/v1/reservations/{reservation_id}/reject` | `actor_id` |
| `cancel` | POST `/v1/reservations/{reservation_id}/cancel` | `actor_id` |
| `availability` | GET `/v1/timelines/{timeline_id}/availability` | None |
| `reservations` | GET `/v1/timelines/{timeline_id}/reservations` | None |

A proposal returns HTTP 201. Other successes return 200. Errors have a JSON `error` field. Expect 400 for malformed input, 403 for a forbidden actor, 404 for a missing record, 409 for conflicts or illegal transitions, 415 for an unsupported content type and 422 for time constraints.

## Code boundaries

| Directory | Responsibility |
| --- | --- |
| [entry](internal/entry/) | HTTP adapters map requests to command and query methods. A trusted worker drives expiry, completion and reconciliation. |
| [core](internal/core/) | Domain values, [use cases](internal/core/app/) and [port interfaces](internal/core/ports/). Production code in this layer imports neither adapter layer. |
| [exit](internal/exit/) | SQLite storage and outbox, interval coordinator, mock catalog and local notification sink. |
| [cmd/reservation](cmd/reservation/) | Composition and server lifecycle. [Assembly](cmd/reservation/assembly/) reads the [entries](.mship/configs/ports/entries.toml), [exits](.mship/configs/ports/exits.toml), [catalog](.mship/configs/adapters.toml) and [plugs](.mship/configs/plugs/). |

Inspect the bindings and run the tests from the repository root.

~~~sh
mua vet --all
mua inspect entries
mua inspect exits --env local
mua inspect exits availabilityReader --env prod
go test -race ./...
go vet ./...
~~~

The [HTTP tests](cmd/reservation/local_test.go) use temporary SQLite files and exercise concurrent confirmations, rollback and restart. The [profile tests](internal/core/app/assembly_test.go) simulate stage and prod with in-memory substitutes.

## Port injection

[Assembly loading](cmd/reservation/assembly/plugs.go) selects the environment once. Each `FKey` qualifies a port by direction. Its `FValue` contains the adapter key and that port’s parameters. For example, this local binding selects the same SQLite file as the writer.

```toml
[exit.availabilityReader]
adapter = "sqliteMain"
path = "data/reservation.db"
```

```go
plan, err := assembly.Load(".")
if err != nil {
    return err
}
value, err := plan.Lookup("exit.availabilityReader")
if err != nil {
    return err
}
fmt.Println(value.AKey) // sqliteMain in local
```

- `Lookup` returns a copy and preserves unresolved references.
- [Inject](cmd/reservation/assembly/inject.go) resolves authorized DSN names through the supplied host callback, once per name. It passes each `(FKey, FValue)` pair to the binding function, exits first. Only the selected adapter receives its own parameters.
- `plan.Assemble(host)` invokes the host factories registered by adapter key, checks Go interfaces and binds the in-process methods. Call a typed method such as `application.Confirm` or look it up by `application.Entry("entry.confirm")`. The host owns shared connections and cleanup.

See the [routing table](docs/01-components.md#adapter-selection) to choose a reader for each query. The domain has no dependency on the adapter registry.

## Engine configuration

Edit the public settings for [local](.mship/env/local.env), [stage](.mship/env/stage.env) or [prod](.mship/env/prod.env). The engine reads only the selected file. Use one assignment per line.

```dotenv
STC_PROPOSAL=24h
STC_CONFIRMED=24h
```

These three files are versioned. Keep private values in `.mship/secrets/` and adapter bindings in `.mship/configs/plugs/`.

| Setting | Initial value | Meaning |
| --- | --- | --- |
| `STC_CONFIRMED` | `24h` | Approval closes this long before the service starts. |
| `STC_PROPOSAL` | `24h` | A proposal must leave at least this long for approval. |

For a Friday 14:00 start, create the proposal by Wednesday 14:00 and confirm it **before** Thursday 14:00, all in UTC. A proposal made earlier has more time for approval. Each reservation keeps its original deadlines across deployments.

The [configuration loader](cmd/reservation/assembly/engine.go) selects `MSA_ENV`, then the manifest default, then `local`. The process variables `STC_PROPOSAL` and `STC_CONFIRMED` override individual values. Use nonnegative Go durations such as `24h`, `90m` or `0s`. An empty override, a malformed duration or a missing environment file fails loading. No secrets are involved.

The assembly plan includes the selected STC values. Use `assembly.LoadSTC(projectDir)` for a standalone settings check. The [integration test](internal/core/app/stc_test.go) demonstrates that wiring with a simulated primary. Run `go test ./cmd/reservation/assembly ./internal/core/app` to check the engine settings and flows. MUA vet checks the public assembly declarations only.

## Deployment boundaries

Stage and prod still require identity verification, access controls, network storage, shared coordination, a service catalog and private connection settings. Their HTTP plugs reference the public `RESERVATION_ORIGIN` process variable. The local notification sink discards deliveries.

## License

Copyright © 2026 Lucas Nicolás Masiero. All rights reserved. See [LICENSE](LICENSE).

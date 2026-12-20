# Reservation · M chip

Reservation allocates time on an offerer's timeline. Several people can propose the same slot. Only a successful confirmation occupies it. A service supplies the duration. A catalog price never triggers payment.

## Design

[![Reservation schematic showing 13 entries, membership, the reservation lifecycle, snapshot queries and 10 exits](.mship/msn/mship-reservation.svg)](.mship/msn/mship-reservation.svg)

[Assembly report](packing/msa_report.md) · [Full SVG](packing/msn_design.svg) · [High-resolution PNG](packing/msn_design.png) · [MSN 2.1.0 source](.mship/msn/mship-reservation.msn)

Follow `confirm` from **ENTRY** into **CORE**. The command claims the reservation ID, reads the current record and locks the interval. The transaction rechecks availability before saving the confirmation and its event together. On the **EXIT** side, the dotted trace shows when the event becomes available to the worker. Follow `reconcile` to see how an older conflicting proposal is invalidated.

The middle two paths read snapshots for display. The bottom section shows token verification, membership and timeline publication. In the [local assembly](.mship/config/exit/plugs/local.toml), both readers share the writer's SQLite file. Each of the ten HTTP and three internal entries has a `walk` for one successful example and a `flow` for its dependencies. Currents illustrate unit demand. The static view hides packets and rates.

<details>
<summary>Render with MUS and regenerate the assembly report with MUA</summary>

Run from the project root with MUS, MUA and librsvg's `rsvg-convert` on your PATH. MUS renders the schematic. MUA packages the supplied SVG, creates the PNG and compares the design with the public declarations across local, stage and production.

~~~sh
file=.mship/msn/mship-reservation
mus vet "$file.msn"
mus static "$file.msn" --theme blueprint --board clean --no-rates --no-packets -o "$file.svg"
mua packing run
~~~

</details>

| View | Question | Start here |
| --- | --- | --- |
| C · Components | Which port can decide whether a slot is free? | [Boundaries and consistency](.mship/docs/component-diagram.md) |
| D · Data | What survives a catalog change or a cancellation? | [Entities, snapshots and interval algebra](.mship/docs/data-diagram.md) |
| F · Flows | What happens when two people try to confirm at once? | [State machine, acquisition and reconciliation](.mship/docs/flow-diagram.md) |

Start with the C diagram and follow a confirmation through D and F. Each document uses Mermaid and LaTeX. The design follows the Entry, Core and Exit model in [MSM](https://studio.microships.org/msm/). The project manifest targets [MSA 0.4.0](https://assembly.microships.org/msa/).

## Run locally

Start [mship-auth v0.2.0](https://github.com/microships/mship-auth/tree/v0.2.0) with `make local` in its own checkout. This runs a simulated Google provider and a real token issuer on loopback. In the Reservation checkout, with Go 1.26.12 or later, run `mua run --env local` or `MSA_ENV=local go run ./cmd/reservation`.

Reservation listens on `127.0.0.1:8083`. Its [local plugs](.mship/config/exit/plugs/local.toml) select issuer `http://127.0.0.1:8082` and audience `mship-auth-local`. [Auth middleware](https://github.com/microships/mship-auth/tree/v0.2.0/pkg/authhttp) verifies the bearer token with the issuer's public keys. Only verified claims enter the request context. Reservation maps the issuer and subject to a local ID and reads roles from the primary on each request.

**Local storage change.** Version 0.2.0 starts with an empty `data/reservation-users.db`. The old `data/reservation.db` and its simulated accounts remain untouched. There is no automatic ownership migration. Every published timeline offers the mock one-hour `consultation`.

### Register and publish

Use a separate Bash terminal with curl, jq and Python 3. The following example uses the local mock sign-in only. It keeps the short-lived token in a shell variable. Run it against a fresh local database.

~~~bash
base=http://127.0.0.1:8083/v1
token=$(curl -fsSL -b '' http://127.0.0.1:8082/v1/iam/google/start | jq -er .access_token)
reservation_api() {
  printf 'Authorization: Bearer %s\n' "$token" | curl -fsS -H @- "$@"
}
reservation_api -X POST "$base/users"
reservation_api -X POST "$base/users/me/offerer"
after_hours() {
  python3 -c 'import datetime as d,sys; print((d.datetime.now(d.timezone.utc)+d.timedelta(hours=int(sys.argv[1]))).isoformat(timespec="seconds"))' "$1"
}
offer=$(jq -n --arg start "$(after_hours 1)" --arg end "$(after_hours 720)" \
  '{start_at:$start,end_at:$end,separation:"10m"}')
timeline=$(reservation_api --json "$offer" "$base/timelines" | jq -er .id)
reservation_api "$base/timelines"
reservation_api "$base/timelines/$timeline/availability"
~~~

The local Google simulator always returns the same account. Repeating registration preserves its ID and roles. On a subsequent run, use the timeline ID from `GET /v1/timelines` instead of publishing a second one. To exercise distinct users, use a separate confirmed local email account in Auth for the reserver, register that identity with its own token and use the owner's token for approval. The tests exercise both roles with separate identities.

### Try the full lifecycle

An offerer retains the reserver role. For a single-account local walkthrough, continue in the same terminal.

~~~bash
proposal=$(jq -n --arg start "$(after_hours 72)" '{service_id:"consultation",start_at:$start}')
id=$(reservation_api --json "$proposal" "$base/timelines/$timeline/proposals" | jq -er .id)
reservation_api -X POST "$base/reservations/$id/confirm"
reservation_api "$base/timelines/$timeline/reservations"
reservation_api -X POST "$base/reservations/$id/cancel"
unset token
~~~

Every HTTP route requires `Authorization: Bearer <access_token>`. Only `createUser` accepts an identity without a local account. The caller cannot supply an `actor_id`, role or owner ID. Use RFC 3339 timestamps and a nonnegative Go duration such as `0s` or `15m` for separation. Commands without fields accept an empty body or an empty JSON object.

| Entry | HTTP route | Fields and access |
| --- | --- | --- |
| `createUser` | POST `/v1/users` | No fields. Create a reserver (201) or return the existing user (200). |
| `becomeOfferer` | POST `/v1/users/me/offerer` | No fields. Add offerer to the caller once. |
| `publishTimeline` | POST `/v1/timelines` | Offerer only. `start_at`, `end_at`, `separation`. One timeline per owner (201). |
| `listTimelines` | GET `/v1/timelines` | Registered users can discover published timelines. |
| `propose` | POST `/v1/timelines/{timeline_id}/proposals` | Reserver. `service_id`, `start_at` (201). |
| `confirm` | POST `/v1/reservations/{reservation_id}/confirm` | Timeline owner only. |
| `reject` | POST `/v1/reservations/{reservation_id}/reject` | Timeline owner only. |
| `cancel` | POST `/v1/reservations/{reservation_id}/cancel` | Either participant before the applicable deadline. |
| `availability` | GET `/v1/timelines/{timeline_id}/availability` | Registered users see free windows. |
| `reservations` | GET `/v1/timelines/{timeline_id}/reservations` | The owner sees all rows. Other users see only their own. |

Missing or invalid tokens return 401. A verified identity without membership or permission receives 403. Key retrieval failures return 503 when verification cannot proceed. Other errors include 400 for invalid input, 404 for missing records, 409 for conflicts, 415 for unsupported media and 422 for time constraints.

## Code boundaries

| Directory | Responsibility |
| --- | --- |
| [entry](internal/entry/) | HTTP adapters map requests to command and query methods. A trusted worker drives expiry, completion and reconciliation. |
| [core](internal/core/) | Domain values, [use cases](internal/core/app/) and [port interfaces](internal/core/ports/). Production code in this layer imports neither adapter layer. |
| [exit](internal/exit/) | SQLite storage and outbox, interval coordinator, mock catalog and local notification sink. |
| [cmd/reservation](cmd/reservation/) | Composition and server lifecycle. [Assembly](cmd/reservation/assembly/) reads the [entries](.mship/config/entry/ports.toml), [exits](.mship/config/exit/ports.toml), [Entry bindings](.mship/config/entry/) and [Exit bindings](.mship/config/exit/). |

Inspect the bindings and run the tests from the repository root.

~~~sh
mua vet --all
mua inspect entries
mua inspect exits --env local
mua inspect exits availabilityReader --env production
go test -race ./...
go vet ./...
~~~

The [HTTP tests](cmd/reservation/local_test.go) use temporary SQLite files and exercise concurrent confirmations, rollback and restart. The [profile tests](internal/core/app/assembly_test.go) simulate stage and production with in-memory substitutes.

## Port injection

[Assembly loading](cmd/reservation/assembly/plugs.go) selects the environment once. Each `FKey` qualifies a port by direction. Its `FValue` contains the adapter key and that port’s parameters. For example, this binding in `config/exit/plugs/local.toml` selects the same SQLite file as the writer.

```toml
[availabilityReader]
adapter = "sqliteMain"
path = "data/reservation-users.db"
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
- [Inject](cmd/reservation/assembly/inject.go) resolves authorized DSN, issuer and audience names through the supplied host callback, once per name. It passes each `(FKey, FValue)` pair to the binding function, exits first. Only the selected adapter receives its own parameters.
- `plan.Assemble(host)` invokes the host factories registered by adapter key, checks Go interfaces and binds the in-process methods. Call a typed method such as `application.Confirm` or look it up by `application.Entry("entry.confirm")`. The host owns shared connections and cleanup.

See the [routing table](.mship/docs/component-diagram.md#adapter-selection) to choose a reader for each query. The domain has no dependency on the adapter registry.

## Engine configuration

Edit the public settings for [local](.mship/variables/local.env), [stage](.mship/variables/stage.env) or [production](.mship/variables/production.env). The engine reads only the selected file. Use one assignment per line.

```dotenv
STC_PROPOSAL=24h
STC_CONFIRMED=24h
```

These three files are versioned. Keep private values in `.mship/secrets/` and adapter bindings in `.mship/config/{entry,exit}/plugs/`.

| Setting | Initial value | Meaning |
| --- | --- | --- |
| `STC_CONFIRMED` | `24h` | Approval closes this long before the service starts. |
| `STC_PROPOSAL` | `24h` | A proposal must leave at least this long for approval. |

For a Friday 14:00 start, create the proposal by Wednesday 14:00 and confirm it **before** Thursday 14:00, all in UTC. A proposal made earlier has more time for approval. Each reservation keeps its original deadlines across deployments.

The [configuration loader](cmd/reservation/assembly/engine.go) selects `MSA_ENV`, then the manifest default, then `local`. The process variables `STC_PROPOSAL` and `STC_CONFIRMED` override individual values. Use nonnegative Go durations such as `24h`, `90m` or `0s`. An empty override, a malformed duration or a missing environment file fails loading. No secrets are involved.

The assembly plan includes the selected STC values. Use `assembly.LoadSTC(projectDir)` for a standalone settings check. The [integration test](internal/core/app/stc_test.go) demonstrates that wiring with a simulated primary. Run `go test ./cmd/reservation/assembly ./internal/core/app` to check the engine settings and flows. MUA vet checks the public assembly declarations only.

## Deployment boundaries

The server runs only in local. Stage and production require a trusted `AUTH_ISSUER`, `AUTH_AUDIENCE`, network storage, shared coordination, a service catalog and private connection settings. Their HTTP plugs reference the public `RESERVATION_ORIGIN` process variable. The local notification sink discards deliveries.

## Upgrade and package

Version 0.2.0 uses MSA 0.4.0 format 3. Start with a clean checkout of the release. Keep existing databases and keys outside that checkout during migration. Update deployment selectors from `prod` to `production` and provision any private profile as `.mship/secrets/production.env`. Keep the previous deployment available for rollback. The host rejects mixed layouts.

The [manifest](.mship/mship.toml) holds commands and release identity. Each area has its own `ports.toml`, `adapters.toml` and `plugs/<environment>.toml`. Use MUA 0.4.0 and MUT 0.3.0 after rendering the MSN source.

~~~sh
mua vet --all
mua meta run
mua packing run
mut tag --class M
mut verify
~~~

[Package index](packing/schema.json) · [Portrait](packing/portrait.svg) · [Distribution record](packing/mst.json)

## License

Copyright © 2026 Lucas Nicolás Masiero. All rights reserved. See [LICENSE](LICENSE).

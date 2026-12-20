# F · Flow diagrams

[C · Components](component-diagram.md) · [D · Data](data-diagram.md) · [Design index](https://github.com/microships/mship-reservation/blob/v0.2.0/README.md)

## Access and publication

```mermaid
sequenceDiagram
    actor Client
    participant HTTP as Entry middleware
    participant Auth as Auth JWKS
    participant App as Commands and queries
    participant DB as Primary directory
    Client->>HTTP: Bearer access token
    opt Public keys need refresh
        HTTP->>Auth: GET /.well-known/jwks.json
        Auth-->>HTTP: Public signing keys
    end
    HTTP->>HTTP: Verify signature, issuer, audience and lifetime
    alt Missing or invalid token
        HTTP-->>Client: 401
    else Verified createUser
        HTTP->>App: CreateUser(issuer, subject)
        App->>DB: Register once and grant reserver
        DB-->>Client: Local ID and roles via HTTP (201 or 200)
    else Other verified request
        HTTP->>App: Resolve actor from issuer and subject
        App->>DB: Load local user and roles
        alt No membership
            HTTP-->>Client: 403
        else Registered
            HTTP->>App: Command or query with local actor
            App->>App: Enforce role and ownership
            App-->>Client: Result via HTTP
        end
    end
```

A registered user may add the offerer role and publish one immutable timeline. Everyone registered can list published timelines and query availability. Only the owner sees all reservations on that timeline. Other users see only rows with their own local reserver ID. Expiry, completion and reconciliation are internal operations.

## 1. State and authority

```mermaid
stateDiagram-v2
    [*] --> PROPOSED : propose
    PROPOSED --> CONFIRMED : confirm
    PROPOSED --> REJECTED : reject
    PROPOSED --> CANCELED : cancel
    PROPOSED --> EXPIRED : deadline reached
    PROPOSED --> INVALIDATED : earlier conflicting confirmation
    CONFIRMED --> CANCELED : cancel before start
    CONFIRMED --> COMPLETED : finish at or after end
    REJECTED --> [*]
    CANCELED --> [*]
    EXPIRED --> [*]
    INVALIDATED --> [*]
    COMPLETED --> [*]
```

| Family | Members | Effect |
| --- | --- | --- |
| Proposal | PROPOSED | May overlap other proposals |
| Occupancy | CONFIRMED | Excludes incompatible intervals |
| History | REJECTED, CANCELED, EXPIRED, INVALIDATED, COMPLETED | Terminal, no occupancy |

The reserver proposes. The timeline owner confirms or rejects. Either participant may cancel a pending proposal before its deadline or a confirmed reservation strictly before its start. At the proposal deadline only expiry or system reconciliation can close the pending record. At the service start a confirmation can no longer be canceled. At its end the system may complete it.

## 2. Propose a slot

The initial check uses the configured margins before any catalog or primary read. The candidate carries a copy of those margins and the selected service. After waiting for the locks, the transaction checks the same margins against a fresh clock. An overlapping pending proposal leaves the slot available.

```mermaid
sequenceDiagram
    actor Reserver
    participant A as Command handler
    participant C as Catalog
    participant L as Coordinator
    participant R as commandReader
    participant W as writer
    Reserver->>A: Propose service and start
    A->>A: Check STC before any lookup
    A->>R: Read offered timeline
    A->>C: Resolve service for owner
    A->>A: Prepare candidate and snapshot margins
    A->>L: Acquire new proposal ID
    A->>L: Acquire interval
    break Interval acquisition fails
        A->>L: Release proposal ID
        A-->>Reserver: Return error
    end
    A->>W: Begin transaction and re-read offer
    A->>W: Query Tx.Availability under claim
    W-->>A: Occupancy, fresh time and revision
    alt Still timely and available
        A->>W: Insert proposal and commit
    else Conflict, deadline or write failure
        A->>W: Roll back
    end
    A->>L: Release interval then proposal ID
    A-->>Reserver: Result · occupancy unchanged
```

Register each release immediately after acquiring its handle. The deferred calls execute in reverse order. A new proposal also uses an insert-only write so a duplicate ID cannot overwrite a committed reservation.

## 3. Confirm a proposal

Confirmation acquires the reservation ID before reading the proposal from the primary. Its stored interval determines the second lock. Approval uses the original snapshot and deadline, even after a configuration change.

$$
I_i=[s_i,e_i+b),\qquad
\mathrm{conflict}(i,j)\iff T_i=T_j\land I_i\cap I_j\ne\varnothing
$$

Only the right edge grows. Expanding both ends of both locks would double the required gap. Disjoint acquisitions can coexist even on one timeline. Physical writes may still serialize in SQLite.

```mermaid
sequenceDiagram
    actor Owner
    participant App as Command handler
    participant Lock as Coordinator
    participant R as commandReader
    participant W as writer + transaction
    participant D as Domain
    Owner->>App: Confirm proposal
    App->>Lock: Acquire reservation ID
    App->>R: Read proposal and immutable timeline on primary
    App->>Lock: Acquire timeline footprint
    App->>W: Begin authoritative transaction
    App->>W: Re-read proposal and query Tx.Availability
    W-->>App: Current state, occupancy and prior conflicts
    App->>D: Decide with fresh time and next revision
    alt Authorized, pending, timely and compatible
        D-->>App: Confirmation and event
        App->>W: Save expected revision + append event
        W-->>App: Commit
    else Guard fails or write fails
        App->>W: Roll back
    end
    App->>Lock: Release interval then reservation
    App-->>Owner: Result
```

Release each acquired handle on every exit, including cancellation, failure to acquire the second lock and a failed commit. An expired proposal cannot be confirmed while the expiry worker is delayed. A failed confirmation leaves the proposal unchanged. A competing confirmation must see the winner even if an asynchronous query is stale.

## 4. Reconcile after commit

```mermaid
sequenceDiagram
    participant W as writer
    participant R as commandReader
    participant O as Durable outbox
    participant J as Reconciler
    participant L as Coordinator
    participant D as Domain
    participant N as Notification adapter
    W->>O: Append confirmation in same commit
    O-->>J: Deliver event, possibly again
    J->>R: Find candidates on primary
    loop Each candidate
        J->>L: Acquire reservation then interval
        J->>W: Re-read proposal in transaction
        J->>D: Evaluate event against proposal
        alt Still eligible
            J->>W: Save invalidation and event atomically
        else Terminal, unrelated or newer
            D-->>J: No change
        end
        J->>L: Release interval then reservation
    end
    J->>O: Acknowledge after successful processing
    opt Notifications enabled
        O-->>N: Deliver committed invalidations by event ID
    end
```

A confirmation at revision $v$ invalidates a pending proposal $P$ when

$$
T_P=T_E\ \land\ v_{created}(P)<v\ \land\ q_P\in\mathcal P\ \land\
\neg\operatorname{compatible}_b(P,E).
$$

The event carries the original interval. For example, proposal A at revision 1 loses to B at 3. B cancels at 4. Proposal C arrives at 5. A delayed event from 3 still invalidates A, leaves C alone and cannot change A twice. An approval must check earlier conflicting confirmations since creation, even after cancellation, so A cannot win during worker lag. Reconciliation never reopens history. For competing terminal transitions the first committed transition wins.

The application handles one trusted confirmation event per call to `Reconcile`. It commits each eligible candidate independently. A delivery worker can retry the event after a failure and acknowledge it once the call succeeds. The local worker polls SQLite every second for up to 100 events and checks every published timeline each minute for expiry and completion. The notification sink discards invalidation notifications. All three maintenance entries run inside the process.

## Verify the flows

The [application tests](https://github.com/microships/mship-reservation/blob/v0.2.0/internal/core/app/commands_test.go), [STC tests](https://github.com/microships/mship-reservation/blob/v0.2.0/internal/core/app/stc_test.go) and [contention tests](https://github.com/microships/mship-reservation/blob/v0.2.0/internal/core/app/coordinator_test.go) run the same commands against a single-timeline in-memory primary. The test primary serializes commits. The coordinator permits disjoint claims to coexist.

| Scenario | Test | Expected observation |
| --- | --- | --- |
| Per-exit routing | [`TestAssembledReservation`](https://github.com/microships/mship-reservation/blob/v0.2.0/internal/core/app/assembly_test.go) | A lagging calendar can show a free slot while the primary refuses a second confirmation. |
| Reconfigured engine | `TestSTCSnapshotSurvivesDeployment` | New proposals observe new margins. Existing deadlines stay fixed. |
| Lock order | `TestProposalAndConfirmationLockOrder` | Acquire ID then interval. Release interval then ID on success and conflict. |
| Stale replica | `TestStaleQueryCannotAuthorizeCommands` | The calendar still shows a gap. The primary refuses both proposal and confirmation. |
| Deadline passes while waiting | `TestDeadlinePassesDuringAcquisition` | No new proposal, occupancy or event. |
| Overlapping confirmations | `TestConcurrentConfirmations` | Exactly one winner for conflicting slots. Both disjoint slots succeed. |
| Commit failure | `TestWriteFailureReleasesBothClaims` | No tentative result escapes. The caller can retry. |
| Winner cancels before delivery | `TestDelayedEventAfterCancellation` | Only the older conflicting proposal is invalidated, once. |
| Reconciliation fails | `TestReconciliationRollbackAndRetry` | The failed write leaves no invalidation event. A retry commits the pair. |

Run `go test -race -count=50 ./internal/core/app` from the module root. This exercises in-process coordination. Run `go test -race ./cmd/reservation` for the [HTTP and SQLite tests](https://github.com/microships/mship-reservation/blob/v0.2.0/cmd/reservation/local_test.go). Two independent connections race to confirm the same slot, and a separate test reopens the database before reconciling a delayed event. These tests cover local persistence and connection isolation.

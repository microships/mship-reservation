# D · Data diagram

[C · Components](component-diagram.md) · [Design index](https://github.com/microships/mship-reservation/blob/v0.2.0/README.md) · [F · Flows](flow-diagram.md)

A timeline has capacity one. Its owner, interval and minimum separation are immutable in this version. An offerer can also reserve. Each offerer has at most one timeline. IDs identify records independently of that restriction.

```mermaid
erDiagram
  USER ||--|{ USER_ROLE : holds
  USER ||--o| TIMELINE : offers
  USER ||--o{ RESERVATION : requests
  USER ||--o{ SERVICE : supplies
  TIMELINE ||--o{ RESERVATION : contains
  RESERVATION ||--|| SERVICE_SNAPSHOT : owns
  SERVICE |o..o{ SERVICE_SNAPSHOT : copied_at_proposal
  RESERVATION ||--o{ EVENT : emits

  USER {
    string id PK
    string issuer
    string subject
  }
  USER_ROLE {
    string user_id PK,FK
    string role PK
  }
  TIMELINE {
    string id PK
    string owner_id UK,FK
    instant start_at
    instant end_at
    duration separation
  }
  SERVICE {
    string id PK
    string offerer_id
    duration duration
  }
  SERVICE_SNAPSHOT {
    string service_id
    string offerer_id
    string name
    string description
    duration duration
    string metadata
  }
  RESERVATION {
    string id PK
    string timeline_id FK
    string reserver_id FK
    instant start_at
    instant end_at
    string state
    instant created_at
    instant expires_at
    duration proposal_window
    duration confirmation_lead
    instant updated_at
    int created_revision
    int revision
  }
  EVENT {
    string id PK
    string reservation_id FK
    string timeline_id FK
    int revision
    string kind
    instant start_at
    instant end_at
  }
```

This is a logical model. The catalog owns the current service. A reservation keeps an independent value snapshot including opaque descriptive metadata. Price and currency may appear there. Historical reservations survive deletion of a catalog item. A timeline revision orders committed changes **within that timeline**. The reservation remembers the revision of its creation and the revision of its last change. Gaps are allowed.

### Local persistence

The [SQLite schema](https://github.com/microships/mship-reservation/blob/v0.2.0/internal/exit/sqlite/schema.sql) enforces a unique pair of issuer and subject. A renewed token maps to the same local UUID. The same subject at a different issuer has a separate account. Registration creates the user and its `reserver` grant atomically. Repeated registration preserves `offerer`. Neither access tokens nor Auth profiles are stored.

$$
(\mathrm{iss},\mathrm{sub}) \longmapsto u.\mathrm{id},\qquad
\{\mathrm{reserver}\} \subseteq \mathrm{roles}(u) \subseteq \{\mathrm{reserver},\mathrm{offerer}\}
$$

The owner and reserver columns reference local user IDs. Published timelines have a unique owner. SQLite stores state and the STC-derived `expires_at` alongside the reservation snapshot. The service and both STC values stay in that snapshot. Acknowledging an event retains confirmation history. The local service catalog supplies a mock consultation for each timeline.

## Time and occupancy

Use absolute instants, positive durations and half-open intervals. The Go domain compares instants at nanosecond precision. An adapter must preserve precision or reject an input it cannot represent.

$$
L=[l_s,l_e),\quad R=[s,s+d),\quad d>0,\qquad l_s\le s<s+d\le l_e
$$

Two reservations overlap for a positive duration exactly when

$$
s_i<e_j\ \land\ s_j<e_i.
$$

Let $b\ge 0$ be the minimum separation on this timeline. A gap of exactly $b$ is valid.

$$
\operatorname{compatible}_b(i,j)\iff e_i+b\le s_j\ \lor\ e_j+b\le s_i
$$

A reservation blocks time through its **state family**. With occupancy family $\mathcal O$, the offered window and the physical free time are

$$
\mathcal B=\{R_i\mid T_i=T,\ q_i\in\mathcal O\},\qquad
A_0=L\setminus\bigcup_{B\in\mathcal B} B.
$$

For a bookable calendar, take the complement of the expanded **occupied** intervals. This leaves a single gap requirement on each side. Do not expand the candidate again when checking containment in this calendar.

$$
A_b=L\setminus\bigcup_{[s,e)\in\mathcal B}[s-b,e+b)
$$

For example, a 09:00–12:00 offer with a 10:00–11:00 confirmation and 15 minutes of separation yields 09:00–09:45 and 11:15–12:00. Two pending proposals in the first gap leave it unchanged. A service must fit in one continuous gap. Time constraints are checked separately.

## State time constraints (STC) and proposal deadline

The engine reads `STC_PROPOSAL` and `STC_CONFIRMED` from the [selected configuration](https://github.com/microships/mship-reservation/blob/v0.2.0/README.md#engine-configuration). Each reservation snapshots these durations at admission. Deploying new settings affects only new proposals, including new proposals on existing timelines. Minimum separation stays with the timeline because all concurrent acquisitions there must agree on their footprint.

At the authoritative evaluation instant $\tau$, the minimum proposal window is $\Delta_p\ge0$ and the confirmation lead is $\Delta_c\ge0$.

$$
E_p=s-\Delta_c,\qquad s-\tau\ge\Delta_p+\Delta_c,\qquad \tau<E_p
$$

The strict inequality prevents creating an already expired proposal when the minimum window is zero. With both margins set to 24 hours and a start 72 hours away, approval closes in 48 hours. The deadline stays fixed throughout the lifecycle.

With the initial settings, the two deadlines relative to the service start are

$$
\tau_{\mathrm{propose}}\le s-48\,\mathrm{h},\qquad
\tau_{\mathrm{confirm}}<s-24\,\mathrm{h}.
$$

The confirmation lead sets the last approval boundary. A confirmed reservation continues occupying its interval after that boundary.

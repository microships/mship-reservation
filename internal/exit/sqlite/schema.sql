CREATE TABLE IF NOT EXISTS users (
    id TEXT NOT NULL PRIMARY KEY,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    UNIQUE(issuer, subject)
);
CREATE TABLE IF NOT EXISTS user_roles (
    user_id TEXT NOT NULL REFERENCES users(id),
    role TEXT NOT NULL CHECK(role IN ('reserver', 'offerer')),
    PRIMARY KEY(user_id,role)
);
CREATE TABLE IF NOT EXISTS timelines (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL UNIQUE REFERENCES users(id),
    revision INTEGER NOT NULL DEFAULT 0,
    data BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS reservations (
    id TEXT PRIMARY KEY,
    timeline_id TEXT NOT NULL REFERENCES timelines(id),
    reserver_id TEXT NOT NULL REFERENCES users(id),
    expires_at TEXT NOT NULL,
    created_revision INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    state TEXT NOT NULL,
    data BLOB NOT NULL,
    UNIQUE(timeline_id, created_revision)
);
CREATE INDEX IF NOT EXISTS by_state ON reservations(timeline_id, state, created_revision);
CREATE TABLE IF NOT EXISTS events (
    id TEXT PRIMARY KEY,
    timeline_id TEXT NOT NULL REFERENCES timelines(id),
    revision INTEGER NOT NULL,
    kind TEXT NOT NULL,
    data BLOB NOT NULL,
    acked INTEGER NOT NULL DEFAULT 0,
    UNIQUE(timeline_id, revision)
);
CREATE INDEX IF NOT EXISTS pending ON events(acked);

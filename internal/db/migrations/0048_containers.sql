-- Spec 081, part 2: a host's containers as Epiak knows them, built from the lists its agent sends
-- (agent_containers), one row per (host, name) across recreations. Removing the host removes them.
CREATE TABLE containers (
    id              INTEGER PRIMARY KEY,
    host_id         INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    name            TEXT    NOT NULL, -- the container label of its series
    engine_name     TEXT    NOT NULL DEFAULT '',
    container_id    TEXT    NOT NULL DEFAULT '',
    image           TEXT    NOT NULL DEFAULT '',
    image_id        TEXT    NOT NULL DEFAULT '',
    compose_project TEXT    NOT NULL DEFAULT '',
    compose_service TEXT    NOT NULL DEFAULT '',
    coolify_kind    TEXT    NOT NULL DEFAULT '', -- application, service or database
    coolify_uuid    TEXT    NOT NULL DEFAULT '',
    ports           TEXT    NOT NULL DEFAULT '[]', -- JSON, agentproto.ContainerPort
    state           TEXT    NOT NULL,              -- the engine's, or gone, or unknown
    health          TEXT    NOT NULL DEFAULT '',
    started_at      TEXT,
    finished_at     TEXT,
    exit_code       INTEGER,
    exit_requested  INTEGER, -- NULL: unknown
    oom_killed      INTEGER NOT NULL DEFAULT 0,
    restart_count   INTEGER NOT NULL DEFAULT 0,
    first_seen      TEXT    NOT NULL,
    last_seen       TEXT    NOT NULL,
    gone_at         TEXT,
    expected        INTEGER NOT NULL DEFAULT 0, -- a person's switch: a vanishing opens an incident
    UNIQUE (host_id, name)
);

-- What the agent last said of a host's engine, which stored list was applied, and when the
-- engine was last seen up or down (epiak_docker_up).
CREATE TABLE container_hosts (
    host_id        INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE,
    engine         TEXT    NOT NULL DEFAULT '',
    engine_version TEXT    NOT NULL DEFAULT '',
    cgroup_v2      INTEGER NOT NULL DEFAULT 0,
    omitted        INTEGER NOT NULL DEFAULT 0,
    applied_at     TEXT    NOT NULL, -- agent_containers.received_at of the list applied
    seen_at        TEXT    NOT NULL, -- the engine's last answer of any kind
    up             INTEGER NOT NULL DEFAULT 1 -- that answer: 1 up, 0 unreachable (epiak_docker_up)
);

-- Spec 087, part 2, review round. A listener missing from a host's report is kept for a day before
-- it counts as closed, so a service that rebinds its port is not a new port each time it comes back;
-- and a firewall that lost protection keeps what it had before, so the reduction ends when that is
-- back.

-- When the listener stopped being in the host's reports; NULL while it is. Deleted, and recorded as
-- port_closed, a day later.
ALTER TABLE host_listeners ADD COLUMN gone_at TEXT;

-- The files of the report before the protection was lost (JSON list of agentproto.FirewallFile); ''
-- when it is not reduced by rules or files.
ALTER TABLE host_firewall ADD COLUMN weakened_from TEXT NOT NULL DEFAULT '';

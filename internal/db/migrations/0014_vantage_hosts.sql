-- Spec 019: the hosts that are Epiak's own path to the network (the gateway, a public address it
-- pings), as host names joined by commas. Empty by default: nothing changes until they are named.

ALTER TABLE settings ADD COLUMN vantage_hosts TEXT NOT NULL DEFAULT '';

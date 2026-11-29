-- Spec 011: the address agents reach Epiak at, apart from the public address people use. Empty
-- follows the public address, then the address the request came in on.

ALTER TABLE settings ADD COLUMN agent_url TEXT NOT NULL DEFAULT '';

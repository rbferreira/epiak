-- Where a check lands (spec 116, FR-030): the address its last connected runs from the server
-- agreed on, kept so that a restart of the server does not forget it (#649). '' until known. It is
-- not configuration: no version moves with it, and it goes with its check.
ALTER TABLE checks ADD COLUMN landing TEXT NOT NULL DEFAULT '';

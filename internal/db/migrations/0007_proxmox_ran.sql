-- Spec 005, T041: whether the reader has seen a guest running. A guest stopped that never ran here
-- is in maintenance; one that ran and stopped opens an incident, so a shutdown by mistake is heard.
ALTER TABLE hosts ADD COLUMN proxmox_ran INTEGER NOT NULL DEFAULT 0;

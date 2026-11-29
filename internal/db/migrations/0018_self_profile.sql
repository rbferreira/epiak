-- Spec 038: the reference profile of ADR-0011 that Epiak's own use is compared against on
-- Settings > Epiak itself: standard (the default) or small (a Raspberry Pi-class machine).

ALTER TABLE settings ADD COLUMN self_profile TEXT NOT NULL DEFAULT 'standard';

-- Indexes on the columns that name an incident, so an incident's page and the pruning of old
-- incidents find its rows without reading the whole table: SQLite needs an index on a child key for
-- ON DELETE SET NULL and CASCADE, and a year of notifications is tens of thousands of deliveries.
CREATE INDEX deliveries_incident ON deliveries (incident_id);
CREATE INDEX repair_proposals_incident ON repair_proposals (incident_id);
CREATE INDEX incidents_merged ON incidents (merged_into) WHERE merged_into IS NOT NULL;

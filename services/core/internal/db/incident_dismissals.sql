-- Deleting an acknowledged alert (#63) added this column to incidents.sql, but
-- databases that already recorded alerts_v2_20260908 never re-run that file.
-- Without it every alert list query fails, so add it as its own step.
ALTER TABLE IF EXISTS incident_acknowledgements ADD COLUMN IF NOT EXISTS dismissed_occurrence_count integer;

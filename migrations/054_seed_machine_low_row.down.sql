-- Removes the entry migration 054 seeded. Saved exercises and logged sets that
-- point at it keep their name; their catalog_id becomes NULL (ON DELETE SET
-- NULL).
DELETE FROM exercise_catalog WHERE category = 'pull' AND name = 'Machine Low Row';

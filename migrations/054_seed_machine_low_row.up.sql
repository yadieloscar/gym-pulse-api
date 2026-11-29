-- Spec 016 catalog amendment (2026-11-28): the plate-loaded low row, which the
-- owner's club floor has and migration 053 left out. Seed data only; no schema
-- change.
--
-- sort_order continues after the pull category's last entry (23), so a first
-- draft (variant 0) keeps its opening picks.
INSERT INTO exercise_catalog (name, category, modality, mechanic, sort_order, pattern, muscle_group, equipment_required, impact, sub_pattern) VALUES
    ('Machine Low Row', 'pull', 'strength', 'compound', 24, 'horizontal_pull', 'back', ARRAY['machines']::text[], 'low', NULL)
ON CONFLICT (category, name) DO NOTHING;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM exercise_catalog WHERE category = 'pull' AND name = 'Machine Low Row') THEN
        RAISE EXCEPTION 'exercise_catalog is missing Machine Low Row';
    END IF;
END $$;

-- Meal prep: a batch is a number of portions of one saved meal that an
-- athlete plans to cook, then eats from. It copies the meal's name, heading,
-- and items when it is added, so changing or deleting the meal later cannot
-- change food that is already cooked. A batch stores no energy or macro
-- values; they are always computed from its foods' current facts. Logging a
-- portion inserts ordinary food_entries rows, which never reference a batch.
-- New tables only: existing data and clients are unaffected.
CREATE TABLE IF NOT EXISTS prep_batches (
    id              UUID PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    -- The meal the batch was added from, while that meal exists. Only used
    -- to offer "prep again"; the batch never reads the meal.
    source_meal_id  UUID REFERENCES saved_meals(id) ON DELETE SET NULL,
    name            TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    section         TEXT CHECK (section IN ('breakfast', 'lunch', 'dinner', 'snacks')),
    portions        SMALLINT NOT NULL CHECK (portions BETWEEN 1 AND 30),
    portions_left   SMALLINT NOT NULL,
    cooked_at       TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ,
    note            TEXT CHECK (note IS NULL OR char_length(note) BETWEEN 1 AND 600),
    revision        BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ck_prep_batches_left CHECK (portions_left BETWEEN 0 AND portions),
    -- A batch still to cook has every portion.
    CONSTRAINT ck_prep_batches_to_cook CHECK (cooked_at IS NOT NULL OR portions_left = portions),
    -- Finished is exactly "cooked with none left"; the stamp only orders the
    -- finished list.
    CONSTRAINT ck_prep_batches_finished CHECK (
        (finished_at IS NOT NULL) = (cooked_at IS NOT NULL AND portions_left = 0)
    )
);

-- The open lists oldest first, and the count for the limit of 20.
CREATE INDEX IF NOT EXISTS ix_prep_batches_user_open
    ON prep_batches(user_id, created_at, id) WHERE finished_at IS NULL;

-- The most recently finished batches.
CREATE INDEX IF NOT EXISTS ix_prep_batches_user_finished
    ON prep_batches(user_id, finished_at DESC, id) WHERE finished_at IS NOT NULL;

-- Referencing side of the saved-meal foreign key, so deleting a meal does
-- not scan.
CREATE INDEX IF NOT EXISTS ix_prep_batches_source_meal
    ON prep_batches(source_meal_id) WHERE source_meal_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS prep_batch_items (
    id               UUID PRIMARY KEY,
    batch_id         UUID NOT NULL REFERENCES prep_batches(id) ON DELETE CASCADE,
    position         SMALLINT NOT NULL CHECK (position BETWEEN 0 AND 19),
    catalog_food_id  UUID REFERENCES food_catalog(id) ON DELETE RESTRICT,
    -- Deferred for the reason migration 040 gives for saved_meal_items:
    -- removing the athlete's identity cascades to user_foods and to
    -- prep_batches as separate statements in no guaranteed order.
    user_food_id     UUID REFERENCES user_foods(id) ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED,
    serving_label    TEXT NOT NULL CHECK (char_length(serving_label) BETWEEN 1 AND 60),
    serving_g        NUMERIC(7,1) NOT NULL CHECK (serving_g > 0 AND serving_g <= 5000),
    -- One portion.
    amount           NUMERIC(5,2) NOT NULL CHECK (amount BETWEEN 0.1 AND 50),
    CONSTRAINT ck_prep_batch_items_food CHECK (
        (catalog_food_id IS NOT NULL) <> (user_food_id IS NOT NULL)
    )
);

-- Item order, and with the position check the cap of 20 items per batch.
CREATE UNIQUE INDEX IF NOT EXISTS ux_prep_batch_items_position
    ON prep_batch_items(batch_id, position);

-- A food and serving once per batch, as in the meal it was copied from.
CREATE UNIQUE INDEX IF NOT EXISTS ux_prep_batch_items_food_serving
    ON prep_batch_items(batch_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label);

-- Referencing side of the private-food foreign key.
CREATE INDEX IF NOT EXISTS ix_prep_batch_items_user_food
    ON prep_batch_items(user_food_id) WHERE user_food_id IS NOT NULL;

-- The Go API is the sole application-data path: RLS on, the Data API roles
-- revoked, and the runtime role given DML through its policy (migration 044).
SELECT gym_pulse_private.secure_table('public.prep_batches');
SELECT gym_pulse_private.secure_table('public.prep_batch_items');

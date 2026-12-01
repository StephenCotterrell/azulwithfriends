-- NULL settings preserve every existing invitation and game as untimed.
ALTER TABLE rooms
    ADD COLUMN clock_initial_minutes smallint CHECK (clock_initial_minutes BETWEEN 1 AND 120),
    ADD COLUMN clock_increment_seconds smallint CHECK (clock_increment_seconds BETWEEN 0 AND 60),
    ADD COLUMN clock_remaining_ms bigint[],
    ADD COLUMN clock_deadline timestamptz,
    -- A server that predates clocks must not advance only the board revision.
    ADD COLUMN clock_revision integer,
    ADD CONSTRAINT room_clock_rules CHECK (
        (clock_initial_minutes IS NULL) = (clock_increment_seconds IS NULL)
        AND (clock_initial_minutes IS NULL OR listed_at IS NULL)
    ),
    ADD CONSTRAINT room_clock_state CHECK (
        (clock_remaining_ms IS NOT NULL) = (clock_initial_minutes IS NOT NULL AND game_revision > 0)
        AND clock_revision IS NOT DISTINCT FROM
            (CASE WHEN clock_remaining_ms IS NOT NULL THEN game_revision END)
        AND (clock_deadline IS NOT NULL) =
            (clock_remaining_ms IS NOT NULL AND game_state->>'finished' = 'false')
        AND (clock_remaining_ms IS NULL OR (
            array_ndims(clock_remaining_ms) = 1 AND array_lower(clock_remaining_ms, 1) = 1
            AND cardinality(clock_remaining_ms) = 2 AND array_position(clock_remaining_ms, NULL) IS NULL
            AND 0 <= ALL(clock_remaining_ms)
        ))
    );

CREATE INDEX rooms_clock_deadline_idx ON rooms(clock_deadline) WHERE clock_deadline IS NOT NULL;

-- An older server can claim seat two without checking the clock rules.
CREATE FUNCTION check_clock_bot_seat() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM rooms WHERE id = NEW.room_id AND clock_initial_minutes IS NOT NULL) THEN
        RAISE EXCEPTION 'A timed room requires human seats'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'room_clock_human_seats';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER room_clock_human_seats
    BEFORE INSERT OR UPDATE OF room_id, is_bot ON room_seats
    FOR EACH ROW WHEN (NEW.is_bot)
    EXECUTE FUNCTION check_clock_bot_seat();

-- The pre-clock rematch writer creates an untimed room and then links it.
-- Abort that transaction before the pair is sent to a game with different rules.
CREATE FUNCTION check_rematch_clock_rules() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM rooms source JOIN rooms target ON target.id = NEW.new_room_id
        WHERE source.id = NEW.room_id AND (source.clock_initial_minutes, source.clock_increment_seconds)
            IS DISTINCT FROM (target.clock_initial_minutes, target.clock_increment_seconds)
    ) THEN
        RAISE EXCEPTION 'A rematch must use the same clock rules'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'room_rematch_clock_rules';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER room_rematch_clock_rules
    BEFORE INSERT OR UPDATE OF room_id, new_room_id ON room_rematches
    FOR EACH ROW WHEN (NEW.new_room_id IS NOT NULL)
    EXECUTE FUNCTION check_rematch_clock_rules();

ALTER TABLE rooms
    ADD COLUMN variant smallint NOT NULL DEFAULT 5 CHECK (variant IN (4, 5, 6, 7)),
    ADD CONSTRAINT room_variant_listing CHECK (variant = 5 OR listed_at IS NULL),
    -- A pre-variant writer can still save its existing five-color game.
    ADD CONSTRAINT room_variant_state CHECK (
        game_state IS NULL OR COALESCE(game_state->'variant', '5'::jsonb) = to_jsonb(variant)
    );

-- Invitations commit to a size even while their second seat is still open.
CREATE FUNCTION reject_room_resize() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'A room cannot change its variant' USING ERRCODE = 'check_violation';
END;
$$;

CREATE TRIGGER room_variant_immutable
    BEFORE UPDATE OF variant ON rooms
    FOR EACH ROW WHEN (OLD.variant IS DISTINCT FROM NEW.variant)
    EXECUTE FUNCTION reject_room_resize();

-- An older server creates a Classic room for every accepted rematch.
-- Reject a mismatched link before its new seats and room can commit.
CREATE FUNCTION check_rematch_variant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM rooms source JOIN rooms target ON target.id = NEW.new_room_id
        WHERE source.id = NEW.room_id AND source.variant <> target.variant
    ) THEN
        RAISE EXCEPTION 'A rematch must use the same variant'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'room_rematch_variant';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER room_rematch_variant
    BEFORE INSERT OR UPDATE OF room_id, new_room_id ON room_rematches
    FOR EACH ROW WHEN (NEW.new_room_id IS NOT NULL)
    EXECUTE FUNCTION check_rematch_variant();

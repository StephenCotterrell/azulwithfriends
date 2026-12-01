CREATE TABLE history_guests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    claimed_at timestamptz
);

-- Existing seats have no recorded history credential. Room-seat sessions
-- continue to work independently and cannot authorize a history lookup.
ALTER TABLE room_seats
    ADD COLUMN history_guest_id uuid REFERENCES history_guests(id) ON DELETE SET NULL,
    ADD CONSTRAINT room_seat_history_human CHECK (history_guest_id IS NULL OR NOT is_bot);

-- A completed replay survives both the next match in a solo room and closing
-- the live room. Its stable match ID includes the original room and first revision.
CREATE TABLE my_games (
    match_id text PRIMARY KEY,
    room_id uuid NOT NULL,
    completed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    board_size smallint NOT NULL CHECK (board_size IN (4, 5, 6, 7)),
    bot_level text,
    names text[] NOT NULL CHECK (cardinality(names) = 2),
    winner smallint NOT NULL CHECK (winner BETWEEN 0 AND 2),
    replay jsonb
);

CREATE INDEX my_games_room_idx ON my_games(room_id);

CREATE TABLE my_game_guest_links (
    guest_id uuid NOT NULL REFERENCES history_guests(id) ON DELETE CASCADE,
    match_id text NOT NULL REFERENCES my_games(match_id) ON DELETE CASCADE,
    seat smallint NOT NULL CHECK (seat BETWEEN 1 AND 2),
    PRIMARY KEY (guest_id, match_id)
);

-- As with turn subscriptions, carry grants forward only for the roles that
-- already read and create private guest credentials.
DO $$
DECLARE app_role name;
BEGIN
    FOR app_role IN
        SELECT DISTINCT grantee.rolname
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl, acldefault('r', c.relowner))) acl
        JOIN pg_roles grantee ON acl.grantee = grantee.oid
        WHERE c.oid = 'sessions'::regclass AND grantee.rolname <> current_user
          AND acl.privilege_type = 'INSERT' AND has_table_privilege(grantee.oid, c.oid, 'SELECT')
    LOOP
        EXECUTE format('GRANT SELECT, INSERT ON history_guests, my_games, my_game_guest_links TO %I', app_role);
        -- SELECT FOR SHARE requires UPDATE privilege on at least one column.
        EXECUTE format('GRANT UPDATE (expires_at) ON history_guests TO %I', app_role);
    END LOOP;
END;
$$;

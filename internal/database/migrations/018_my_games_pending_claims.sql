-- A claimed browser may still have assigned seats. Preserve only the specific
-- unfinished match, so a later rematch does not inherit account ownership.
CREATE TABLE history_claim_pending_matches (
    -- A room FK would take a room lock while claim holds the guest lock.
    -- Completion and room closure remove reservations using this key.
    room_id uuid NOT NULL,
    first_revision integer NOT NULL CHECK (first_revision > 0),
    seat smallint NOT NULL CHECK (seat BETWEEN 1 AND 2),
    guest_id uuid NOT NULL REFERENCES history_guest_claims(guest_id) ON DELETE CASCADE,
    PRIMARY KEY (room_id, first_revision, seat)
);

CREATE INDEX room_seats_history_guest_idx ON room_seats(history_guest_id) WHERE history_guest_id IS NOT NULL;

DO $$
DECLARE app_role name;
BEGIN
    FOR app_role IN
        SELECT DISTINCT grantee.rolname
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl, acldefault('r', c.relowner))) acl
        JOIN pg_roles grantee ON grantee.oid = acl.grantee
        WHERE c.oid = 'history_guest_claims'::regclass AND grantee.rolname <> current_user
          AND acl.privilege_type = 'INSERT' AND has_table_privilege(grantee.oid, c.oid, 'SELECT')
    LOOP
        EXECUTE format('GRANT SELECT, INSERT, DELETE ON history_claim_pending_matches TO %I', app_role);
    END LOOP;
END;
$$;

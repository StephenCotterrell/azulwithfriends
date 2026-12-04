-- Table-level grants already cover new columns. Older installations can
-- instead limit the room-seat role to the columns known when it was created.
DO $$
DECLARE app_role record;
BEGIN
    FOR app_role IN
        SELECT DISTINCT grantee.rolname, grantee.oid
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl, acldefault('r', c.relowner))) acl
        JOIN pg_roles grantee ON grantee.oid = acl.grantee
        WHERE c.oid = 'sessions'::regclass AND grantee.rolname <> current_user
          AND acl.privilege_type = 'INSERT' AND has_table_privilege(grantee.oid, c.oid, 'SELECT')
    LOOP
        IF has_column_privilege(app_role.oid, 'room_seats'::regclass, 'player_id', 'SELECT') THEN
            EXECUTE format('GRANT SELECT (history_guest_id) ON room_seats TO %I', app_role.rolname);
        END IF;
        IF has_column_privilege(app_role.oid, 'room_seats'::regclass, 'player_id', 'INSERT') THEN
            EXECUTE format('GRANT INSERT (history_guest_id) ON room_seats TO %I', app_role.rolname);
        END IF;
    END LOOP;
END;
$$;

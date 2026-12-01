-- A rematch offer may carry the offerer's new browser credential forward to
-- the next match. Existing offers and seats keep their prior ownership.
ALTER TABLE room_rematches
    ADD COLUMN offered_history_guest_id uuid REFERENCES history_guests(id) ON DELETE SET NULL,
    ADD COLUMN offered_history_attempt integer;

-- Carry account-history permissions forward for application roles that can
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
        EXECUTE format('GRANT SELECT, INSERT ON history_accounts, my_game_account_links, history_guest_claims TO %I', app_role);
        EXECUTE format('GRANT UPDATE (subject) ON history_accounts TO %I', app_role);
        EXECUTE format('GRANT UPDATE (claimed_at) ON history_guests TO %I', app_role);
        EXECUTE format('GRANT UPDATE (history_guest_id) ON room_seats TO %I', app_role);
        EXECUTE format('GRANT SELECT (offered_history_guest_id, offered_history_attempt), INSERT (offered_history_guest_id, offered_history_attempt), UPDATE (offered_history_guest_id, offered_history_attempt) ON room_rematches TO %I', app_role);
    END LOOP;
END;
$$;

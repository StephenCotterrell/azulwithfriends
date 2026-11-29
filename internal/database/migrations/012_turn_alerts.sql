-- Each anonymous cookie remembers one opted-in browser subscription. Deleting
-- the session also deletes the provider capability and encryption keys.
CREATE TABLE turn_subscriptions (
    session_hash bytea PRIMARY KEY REFERENCES sessions(token_hash) ON DELETE CASCADE,
    endpoint text UNIQUE NOT NULL,
    p256dh text NOT NULL,
    auth text NOT NULL,
    enabled_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- Carry access forward for application roles that can create and read guest
-- credentials. Read-only/reporting roles do not need provider capabilities.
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
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON turn_subscriptions TO %I', app_role);
    END LOOP;
END;
$$;

-- Rows count attempts for this pilot for the database's entire lifetime.
-- Room closure and account/history deletion must never replenish the budget.
CREATE TABLE practice_question_attempts (
    global_slot smallint PRIMARY KEY,
    account_slot smallint NOT NULL,
    account_key bytea NOT NULL CHECK (octet_length(account_key) = 32),
    turn_key bytea NOT NULL UNIQUE CHECK (octet_length(turn_key) = 32),
    attempt_key bytea NOT NULL UNIQUE CHECK (octet_length(attempt_key) = 32),
    global_limit smallint NOT NULL CHECK (global_limit BETWEEN 1 AND 12),
    account_limit smallint NOT NULL CHECK (account_limit BETWEEN 1 AND 6),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (global_slot BETWEEN 1 AND global_limit),
    CHECK (account_slot BETWEEN 1 AND account_limit),
    UNIQUE (account_key, account_slot)
);

-- Closing a reservation releases the in-flight gate. It never returns a slot.
CREATE TABLE practice_question_completions (
    attempt_key bytea PRIMARY KEY REFERENCES practice_question_attempts(attempt_key),
    completed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

REVOKE ALL ON practice_question_attempts, practice_question_completions FROM PUBLIC;
DO $$
DECLARE app_role name;
BEGIN
    -- Explicitly narrow broad ALTER DEFAULT PRIVILEGES on these new tables.
    FOR app_role IN
        SELECT DISTINCT grantee.rolname
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(c.relacl) acl
        JOIN pg_roles grantee ON grantee.oid = acl.grantee
        WHERE c.oid IN ('practice_question_attempts'::regclass, 'practice_question_completions'::regclass)
          AND acl.grantee <> c.relowner
    LOOP
        EXECUTE format('REVOKE ALL ON practice_question_attempts, practice_question_completions FROM %I', app_role);
    END LOOP;
    FOR app_role IN
        SELECT DISTINCT grantee.rolname
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(c.relacl) acl
        JOIN pg_roles grantee ON grantee.oid = acl.grantee
        WHERE c.oid = 'history_accounts'::regclass AND acl.grantee <> c.relowner
          AND acl.privilege_type = 'INSERT' AND has_table_privilege(grantee.oid, c.oid, 'SELECT')
    LOOP
        EXECUTE format('GRANT SELECT, INSERT ON practice_question_attempts, practice_question_completions TO %I', app_role);
    END LOOP;
END;
$$;

-- The Azul account ID is independent of the identity provider. Only a
-- verified issuer and subject may be used to resolve this mapping.
CREATE TABLE history_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    issuer text NOT NULL CHECK (issuer <> ''),
    subject text NOT NULL CHECK (subject <> ''),
    UNIQUE (issuer, subject)
);

CREATE TABLE my_game_account_links (
    account_id uuid NOT NULL REFERENCES history_accounts(id) ON DELETE CASCADE,
    match_id text NOT NULL REFERENCES my_games(match_id) ON DELETE CASCADE,
    seat smallint NOT NULL CHECK (seat BETWEEN 1 AND 2),
    PRIMARY KEY (account_id, match_id)
);

-- The receipt provides one-time transfer and safe retry to the same account.
CREATE TABLE history_guest_claims (
    guest_id uuid PRIMARY KEY REFERENCES history_guests(id),
    account_id uuid NOT NULL REFERENCES history_accounts(id),
    game_count integer NOT NULL CHECK (game_count > 0),
    added_count integer NOT NULL CHECK (added_count BETWEEN 0 AND game_count)
);

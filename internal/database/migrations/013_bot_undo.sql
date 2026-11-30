ALTER TABLE rooms
    ADD COLUMN bot_undo_mode text NOT NULL DEFAULT 'off'
        CHECK (bot_undo_mode IN ('off', 'once', 'unlimited')),
    ADD COLUMN bot_undo_state jsonb;

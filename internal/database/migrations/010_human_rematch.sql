CREATE TABLE room_rematches (
    room_id uuid PRIMARY KEY REFERENCES rooms(id) ON DELETE CASCADE,
    attempt integer NOT NULL CHECK (attempt > 0),
    offered_by smallint NOT NULL CHECK (offered_by BETWEEN 1 AND 2),
    status text NOT NULL CHECK (status IN ('offered', 'declined', 'cancelled', 'ready')),
    new_room_id uuid UNIQUE REFERENCES rooms(id),
    CHECK ((status = 'ready') = (new_room_id IS NOT NULL))
);

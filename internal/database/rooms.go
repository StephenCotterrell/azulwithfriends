package database

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const roomCapacity = 2

var (
	ErrClockPrivate        = errors.New("Chess clocks are available only in private games between two people.")
	ErrClockRange          = errors.New("Choose 1–120 minutes per player and 0–60 seconds per move.")
	ErrRoomFull            = errors.New("room is full")
	ErrExperimentalListing = errors.New("Experimental rooms are link only.")
	ErrExperimentalBot     = errors.New("That bot difficulty is unavailable for this board size.")
)

type ClockRules struct {
	InitialMinutes   int `json:"initialMinutes"`
	IncrementSeconds int `json:"incrementSeconds"`
}

type RoomOptions struct {
	Variant    int
	Listed     bool
	ClockRules *ClockRules
}

func (o RoomOptions) Validate() error {
	if o.Listed && o.ClockRules != nil {
		return ErrClockPrivate
	}
	if o.Listed && o.Variant != game.ClassicSize {
		return ErrExperimentalListing
	}
	if r := o.ClockRules; r != nil && (r.InitialMinutes < 1 || r.InitialMinutes > 120 || r.IncrementSeconds < 0 || r.IncrementSeconds > 60) {
		return ErrClockRange
	}
	return nil
}

type Room struct {
	ID            string         `json:"id"`
	Slug          string         `json:"slug"`
	Variant       int            `json:"variant"`
	Listed        bool           `json:"listed"`
	Seats         []Seat         `json:"seats"`
	YourSeat      int            `json:"yourSeat"`
	Game          *RoomGame      `json:"game"`
	DraftMotion   *DraftMotion   `json:"draftMotion,omitempty"`
	OpeningMotion *DraftPosition `json:"openingMotion,omitempty"`
	ClockRules    *ClockRules    `json:"clockRules,omitempty"`
	HumanRematch  *HumanRematch  `json:"humanRematch,omitempty"`
}

type RoomGame struct {
	Revision    int        `json:"revision"`
	MatchID     string     `json:"matchId"`
	Clock       *GameClock `json:"clock,omitempty"`
	PrivateSolo bool       `json:"privateSolo,omitempty"`
	game.View
	*BotUndo
}

type Seat struct {
	Number      int           `json:"number"`
	DisplayName string        `json:"displayName"`
	IsBot       bool          `json:"isBot"`
	BotLevel    game.BotLevel `json:"botLevel,omitempty"`
}

func seatLabel(number int, name string, level game.BotLevel) Seat {
	if level != "" {
		name = "Azul Bot"
	} else if name == "" {
		name = "Player " + strconv.Itoa(number)
	}
	return Seat{Number: number, DisplayName: name, IsBot: level != "", BotLevel: level}
}

// NewHash identifies a candidate session. The caller issues its cookie only
// when the room transaction reports that it created a session.
type RoomSession struct {
	ExistingHash []byte
	NewHash      []byte
	ExpiresAt    time.Time
	HistoryHash  []byte
}

type roomReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// GetRoom normally takes a single read-only snapshot. A seated player who
// observes an overdue clock receives the settled result even after a missed
// worker wakeup. An invitation preview never has access to a running clock.
func GetRoom(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte) (Room, error) {
	snapshot, err := readRoom(ctx, pool, id, sessionHash)
	if err != nil {
		return Room{}, err
	}
	clock := snapshot.clock
	if clock == nil || clock.Deadline == nil || clock.Deadline.After(clock.ServerNow) {
		return snapshot.publicRoom(), nil
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockRoom(ctx, tx, id); err != nil {
		return Room{}, err
	}
	// A move or the worker may have committed while this read waited.
	// Recheck both the seat's visibility and the current turn's deadline.
	snapshot, err = readRoom(ctx, tx, id, sessionHash)
	if err != nil {
		return Room{}, err
	}
	if clock := snapshot.clock; clock != nil && clock.Deadline != nil {
		cutoff, err := databaseTime(ctx, tx)
		if err != nil {
			return Room{}, err
		}
		if !clock.Deadline.After(cutoff) {
			return commitTimeout(ctx, tx, snapshot, cutoff)
		}
		clock.ServerNow = cutoff
	}
	return snapshot.publicRoom(), nil
}

func readPublicRoom(ctx context.Context, db roomReader, id string, sessionHash []byte) (Room, error) {
	snapshot, err := readRoom(ctx, db, id, sessionHash)
	if err != nil {
		return Room{}, err
	}
	return snapshot.publicRoom(), nil
}

// The private state is separate from Room, the response sent to a browser.
type roomSnapshot struct {
	practiceAccountID   string // Server-only ownership, separate from the game engine and browser history.
	room                Room
	hasListing          bool // The listing setting persists when a full room leaves the lobby.
	state               *game.State
	clock               *GameClock
	revision            int
	rematchFromRevision int
	undoMode            UndoMode
	undoState           *botUndoState
}

func (s roomSnapshot) publicRoom() Room {
	if s.state != nil {
		s.room.Game = &RoomGame{Revision: s.revision, MatchID: s.matchID(), Clock: s.clock, View: s.state.View()}
		if s.room.YourSeat == 1 && s.isBotGame() {
			s.room.Game.PrivateSolo = !s.hasListing && s.room.ClockRules == nil
			s.room.Game.BotUndo = &BotUndo{
				UndoMode: s.undoMode, CanUndo: s.canUndo(),
				UndoUsedThisRound: s.undoMode == UndoOnce && s.undoState != nil && s.undoState.Round == s.state.Round && s.undoState.Used,
			}
		}
	}
	return s.room
}

func (s roomSnapshot) isBotGame() bool {
	return len(s.room.Seats) == roomCapacity && s.room.Seats[1].IsBot
}

func (s roomSnapshot) matchID() string {
	return roomMatchID(s.room.ID, s.rematchFromRevision)
}

func roomMatchID(roomID string, rematchFromRevision int) string {
	// The first revision of each match is unique within its room, including
	// matches already in progress when recording was introduced.
	return roomID + ":" + strconv.Itoa(rematchFromRevision+1)
}

// Both lookups use a unique index. Legacy UUIDs have four hyphens, whereas
// the four-word room name has three. HTTP validates keys before calling here.
func roomKeyColumn(key string) string {
	if strings.Count(key, "-") == 4 {
		return "r.id"
	}
	return "r.slug"
}

func readRoom(ctx context.Context, db roomReader, key string, sessionHash []byte) (roomSnapshot, error) {
	return readRoomFor(ctx, db, key, sessionHash, nil)
}

// Ordinary callers cannot open account practice rooms, even with a room ID or
// seat cookie. Practice callers must match both the account and the live seat.
func readRoomFor(ctx context.Context, db roomReader, key string, sessionHash []byte, owner *VerifiedHistoryIdentity) (roomSnapshot, error) {
	access := ordinaryRoom
	args := []any{key, sessionHash, game.BotCompetitive}
	if owner != nil {
		if !owner.present() || len(sessionHash) == 0 {
			return roomSnapshot{}, pgx.ErrNoRows
		}
		access = ownedPracticeRoom
		args = append(args, owner.Issuer, owner.Subject)
	}
	rows, err := db.Query(ctx, `
		SELECT r.id::text, r.slug, r.variant, COALESCE(`+listingActive+`, false), r.listed_at IS NOT NULL,
		       seat.number, COALESCE(p.display_name, ''),
		       CASE WHEN seat.is_bot THEN COALESCE(seat.bot_level, $3) ELSE '' END,
		       s.player_id IS NOT NULL, COALESCE(r.game_state->>'accountPracticeOwner', ''), r.game_revision, r.rematch_from_revision, r.bot_undo_mode,
		       CASE WHEN s.player_id IS NOT NULL THEN r.game_state END,
		       CASE WHEN s.player_id IS NOT NULL AND seat.number = 1 THEN r.bot_undo_state END,
		       CASE WHEN s.player_id IS NOT NULL AND proposal.room_id IS NOT NULL THEN
		         jsonb_build_object('attempt', proposal.attempt, 'offeredBy', proposal.offered_by,
		                            'status', proposal.status, 'roomSlug', next_room.slug)
		       END,
		       CASE WHEN r.clock_initial_minutes IS NOT NULL THEN
		         jsonb_build_object('initialMinutes', r.clock_initial_minutes, 'incrementSeconds', r.clock_increment_seconds)
		       END, r.clock_remaining_ms, r.clock_deadline, statement_timestamp()
		FROM room_seats seat
		JOIN rooms r ON r.id = seat.room_id
		LEFT JOIN players p ON p.id = seat.player_id
		LEFT JOIN sessions s ON s.player_id = p.id AND s.token_hash = $2 AND s.expires_at > now()
		LEFT JOIN room_rematches proposal ON proposal.room_id = r.id
		LEFT JOIN rooms next_room ON next_room.id = proposal.new_room_id
		WHERE `+roomKeyColumn(key)+` = $1 AND `+access+` ORDER BY seat.number`, args...)
	if err != nil {
		return roomSnapshot{}, err
	}
	defer rows.Close()
	var snapshot roomSnapshot
	for rows.Next() {
		var number int
		var name string
		var level game.BotLevel
		var ownsSeat bool
		var state *game.State
		var undoState *botUndoState
		var proposal *HumanRematch
		var remaining []int64
		var deadline *time.Time
		var now time.Time
		if err := rows.Scan(&snapshot.room.ID, &snapshot.room.Slug, &snapshot.room.Variant, &snapshot.room.Listed, &snapshot.hasListing, &number, &name, &level, &ownsSeat, &snapshot.practiceAccountID, &snapshot.revision, &snapshot.rematchFromRevision, &snapshot.undoMode, &state, &undoState, &proposal, &snapshot.room.ClockRules, &remaining, &deadline, &now); err != nil {
			return roomSnapshot{}, err
		}
		snapshot.room.Seats = append(snapshot.room.Seats, seatLabel(number, name, level))
		if ownsSeat {
			snapshot.room.YourSeat = number
			snapshot.state = state
			if len(remaining) == 2 {
				snapshot.clock = &GameClock{RemainingMS: [2]int64{remaining[0], remaining[1]}, Deadline: deadline, ServerNow: now}
			}
			snapshot.undoState = undoState
			snapshot.room.HumanRematch = proposal
		}
	}
	if err := rows.Err(); err != nil {
		return roomSnapshot{}, err
	}
	// Room creation always commits its first seat in the same transaction.
	if len(snapshot.room.Seats) == 0 || owner != nil && !snapshot.isAccountPractice() {
		return roomSnapshot{}, pgx.ErrNoRows
	}
	if len(snapshot.room.Seats) == roomCapacity || snapshot.revision != 0 {
		snapshot.room.Listed = false
	}
	return snapshot, nil
}

// insertRoom commits the invitation's rules when its slug is first assigned.
func insertRoom(ctx context.Context, tx pgx.Tx, opts RoomOptions) (Room, error) {
	var initial, increment *int
	if opts.ClockRules != nil {
		initial, increment = &opts.ClockRules.InitialMinutes, &opts.ClockRules.IncrementSeconds
	}
	room := Room{Listed: opts.Listed, Variant: opts.Variant, ClockRules: opts.ClockRules}
	err := tx.QueryRow(ctx, `
		INSERT INTO rooms (listed_at, variant, clock_initial_minutes, clock_increment_seconds)
		VALUES (CASE WHEN $1::boolean THEN statement_timestamp() END, $2, $3, $4)
		RETURNING id::text, slug`, opts.Listed, opts.Variant, initial, increment).Scan(&room.ID, &room.Slug)
	return room, err
}

func CreateRoom(ctx context.Context, pool *pgxpool.Pool, session RoomSession, opts RoomOptions) (Room, bool, error) {
	if err := opts.Validate(); err != nil {
		return Room{}, false, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, false, err
	}
	defer tx.Rollback(ctx)
	room, err := insertRoom(ctx, tx, opts)
	if err != nil {
		return Room{}, false, err
	}
	return seatAndCommit(ctx, tx, room, session)
}

func JoinRoom(ctx context.Context, pool *pgxpool.Pool, id string, session RoomSession, fromLobby bool) (Room, bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, false, err
	}
	defer tx.Rollback(ctx)
	// Serialize seat claims. The following SELECT gets a fresh read-committed
	// snapshot after the previous claimant releases this room's row lock.
	if err := lockRoom(ctx, tx, id); err != nil {
		return Room{}, false, err
	}
	room, err := readPublicRoom(ctx, tx, id, session.ExistingHash)
	if err != nil {
		return Room{}, false, err
	}
	if fromLobby && (room.Variant != game.ClassicSize || room.ClockRules != nil) {
		return Room{}, false, ErrNotListed
	}
	if room.YourSeat != 0 {
		return room, false, nil
	}
	if len(room.Seats) >= roomCapacity {
		return Room{}, false, ErrRoomFull
	}
	if fromLobby && !room.Listed {
		return Room{}, false, ErrNotListed
	}
	return seatAndCommit(ctx, tx, room, session)
}

func lockRoom(ctx context.Context, tx pgx.Tx, id string) error {
	var locked int
	return tx.QueryRow(ctx, "SELECT 1 FROM rooms r WHERE "+roomKeyColumn(id)+" = $1 FOR UPDATE", id).Scan(&locked)
}

func lockHostRoom(ctx context.Context, tx pgx.Tx, key string, sessionHash []byte) (Room, error) {
	if err := lockRoom(ctx, tx, key); err != nil {
		return Room{}, err
	}
	room, err := readPublicRoom(ctx, tx, key, sessionHash)
	if err != nil {
		return Room{}, err
	}
	if room.YourSeat != 1 {
		return Room{}, ErrNotHost
	}
	return room, nil
}

func seatAndCommit(ctx context.Context, tx pgx.Tx, room Room, session RoomSession) (Room, bool, error) {
	room, newSession, err := seatPlayer(ctx, tx, room, session)
	if err != nil {
		return Room{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, false, err
	}
	return room, newSession, nil
}

func seatPlayer(ctx context.Context, tx pgx.Tx, room Room, session RoomSession) (Room, bool, error) {
	var player Player
	if len(session.ExistingHash) > 0 {
		var err error
		player, err = FindPlayer(ctx, tx, session.ExistingHash)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Room{}, false, err
		}
	}
	newSession := player.ID == ""
	if newSession {
		var err error
		player, err = CreatePlayer(ctx, tx, session.NewHash, "", session.ExpiresAt)
		if err != nil {
			return Room{}, false, err
		}
	}
	room.YourSeat = len(room.Seats) + 1
	historyGuestID, err := findSeatHistoryGuest(ctx, tx, session.HistoryHash)
	if err != nil {
		return Room{}, false, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO room_seats (room_id, number, player_id, history_guest_id) VALUES ($1, $2, $3, $4)", room.ID, room.YourSeat, player.ID, historyGuestID); err != nil {
		return Room{}, false, err
	}
	room.Seats = append(room.Seats, seatLabel(room.YourSeat, player.DisplayName, ""))
	if len(room.Seats) == roomCapacity {
		room.Listed = false
	}
	return room, newSession, nil
}

// Room-seat authorization is separate. A missing browser credential can still
// take a seat or use the previously recorded guest link for a new rematch.
func findSeatHistoryGuest(ctx context.Context, tx pgx.Tx, historyHash []byte) (*string, error) {
	if len(historyHash) == 0 {
		return nil, nil
	}
	id, err := FindHistoryGuest(ctx, tx, historyHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

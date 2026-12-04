package database

import (
	"context"
	"errors"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrHumanRematchUnavailable = errors.New("You can offer a rematch after finishing a game against another player.")

type HumanRematch struct {
	Attempt   int    `json:"attempt"`
	OfferedBy int    `json:"offeredBy"`
	Status    string `json:"status"`
	RoomSlug  string `json:"roomSlug,omitempty"`
}

type RematchResponse string

const (
	OfferRematch   RematchResponse = "offer"
	AcceptRematch  RematchResponse = "accept"
	DeclineRematch RematchResponse = "decline"
	CancelRematch  RematchResponse = "cancel"
)

// RespondToRematch serializes replies on the finished room. Each reply names
// its attempt so a delayed response cannot apply to a later invitation.
func RespondToRematch(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, attempt int, response RematchResponse, historyHash []byte) (Room, error) {
	if len(sessionHash) == 0 {
		return Room{}, ErrNoSeat
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, err
	}
	defer tx.Rollback(ctx)

	if err := lockRoom(ctx, tx, id); err != nil {
		return Room{}, err
	}
	snapshot, err := readRoom(ctx, tx, id, sessionHash)
	if err != nil {
		return Room{}, err
	}
	room := snapshot.publicRoom()
	if room.YourSeat == 0 {
		return Room{}, ErrNoSeat
	}
	if room.Game == nil || !room.Game.Finished || len(room.Seats) != roomCapacity || room.Seats[1].IsBot {
		return Room{}, ErrHumanRematchUnavailable
	}

	previous := HumanRematch{}
	if room.HumanRematch != nil {
		previous = *room.HumanRematch
	}
	if response == OfferRematch && attempt == previous.Attempt+1 && previous.Status != "offered" && previous.Status != "ready" {
		guestID, err := findSeatHistoryGuest(ctx, tx, historyHash)
		if err != nil {
			return Room{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO room_rematches (room_id, attempt, offered_by, status, offered_history_guest_id, offered_history_attempt)
			VALUES ($1, $2, $3, 'offered', $4, $2)
			ON CONFLICT (room_id) DO UPDATE
			SET attempt = EXCLUDED.attempt, offered_by = EXCLUDED.offered_by, status = EXCLUDED.status,
			    offered_history_guest_id = EXCLUDED.offered_history_guest_id,
			    offered_history_attempt = EXCLUDED.offered_history_attempt`, room.ID, attempt, room.YourSeat, guestID); err != nil {
			return Room{}, err
		}
		room.HumanRematch = &HumanRematch{Attempt: attempt, OfferedBy: room.YourSeat, Status: "offered"}
		return room, tx.Commit(ctx)
	}
	if attempt != previous.Attempt || previous.Status != "offered" {
		return room, nil
	}

	offeredByYou := previous.OfferedBy == room.YourSeat
	switch {
	case !offeredByYou && (response == OfferRematch || response == AcceptRematch):
		// Two players offering the same attempt concurrently have both agreed.
		guestID, err := findSeatHistoryGuest(ctx, tx, historyHash)
		if err != nil {
			return Room{}, err
		}
		slug, err := createHumanRematch(ctx, tx, room, guestID)
		if err != nil {
			return Room{}, err
		}
		room.HumanRematch.Status = "ready"
		room.HumanRematch.RoomSlug = slug
		return room, nil
	case offeredByYou && response == CancelRematch:
		room.HumanRematch.Status = "cancelled"
	case !offeredByYou && response == DeclineRematch:
		room.HumanRematch.Status = "declined"
	default:
		return room, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE room_rematches SET status = $2, offered_history_guest_id = NULL, offered_history_attempt = NULL
		WHERE room_id = $1`, room.ID, room.HumanRematch.Status); err != nil {
		return Room{}, err
	}
	return room, tx.Commit(ctx)
}

func createHumanRematch(ctx context.Context, tx pgx.Tx, previous Room, acceptedGuestID *string) (string, error) {
	room, err := insertRoom(ctx, tx, RoomOptions{Variant: previous.Variant, ClockRules: previous.ClockRules})
	if err != nil {
		return "", err
	}
	// Each seat may use a credential supplied by its own authenticated action.
	// Recheck the offerer's credential in case it was consumed while waiting.
	// Older writers can change the offer but cannot move its credential to a new attempt.
	seats, err := tx.Exec(ctx, `
		WITH offered_guest AS (
			SELECT guest.id FROM room_rematches offer
			JOIN history_guests guest ON guest.id = offer.offered_history_guest_id
			WHERE offer.room_id = $2 AND offer.offered_history_attempt = offer.attempt
			  AND guest.claimed_at IS NULL AND guest.expires_at > statement_timestamp()
			FOR SHARE OF guest
		), available_seat_guests AS (
			SELECT seat.number, guest.id FROM room_seats seat
			JOIN history_guests guest ON guest.id = seat.history_guest_id
			WHERE seat.room_id = $2 AND guest.claimed_at IS NULL AND guest.expires_at > statement_timestamp()
			ORDER BY guest.id, seat.number FOR SHARE OF guest
		)
		INSERT INTO room_seats (room_id, number, player_id, history_guest_id)
		SELECT $1, seat.number, seat.player_id,
		       CASE WHEN seat.number = offer.offered_by THEN COALESCE((SELECT id FROM offered_guest), available.id)
		            ELSE COALESCE($3::uuid, available.id) END
		FROM room_seats seat JOIN room_rematches offer ON offer.room_id = seat.room_id
		LEFT JOIN available_seat_guests available ON available.number = seat.number
		WHERE seat.room_id = $2 AND NOT seat.is_bot`, room.ID, previous.ID, acceptedGuestID)
	if err != nil {
		return "", err
	}
	if seats.RowsAffected() != roomCapacity {
		return "", ErrHumanRematchUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE room_rematches SET status = 'ready', new_room_id = $2,
		offered_history_guest_id = NULL, offered_history_attempt = NULL
		WHERE room_id = $1`, previous.ID, room.ID); err != nil {
		return "", err
	}
	state, err := game.NewWithVariant(room.Variant)
	if err != nil {
		return "", err
	}
	// This commits the new room, player seats, opening history and offer together.
	_, err = commitGame(ctx, tx, roomSnapshot{room: room, state: &state}, false, historyWrite{})
	return room.Slug, err
}

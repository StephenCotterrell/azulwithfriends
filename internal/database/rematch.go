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
func RespondToRematch(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, attempt int, response RematchResponse) (Room, error) {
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
		if _, err := tx.Exec(ctx, `
			INSERT INTO room_rematches (room_id, attempt, offered_by, status)
			VALUES ($1, $2, $3, 'offered')
			ON CONFLICT (room_id) DO UPDATE
			SET attempt = EXCLUDED.attempt, offered_by = EXCLUDED.offered_by, status = EXCLUDED.status`,
			room.ID, attempt, room.YourSeat); err != nil {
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
		slug, err := createHumanRematch(ctx, tx, room)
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
	if _, err := tx.Exec(ctx, "UPDATE room_rematches SET status = $2 WHERE room_id = $1", room.ID, room.HumanRematch.Status); err != nil {
		return Room{}, err
	}
	return room, tx.Commit(ctx)
}

func createHumanRematch(ctx context.Context, tx pgx.Tx, previous Room) (string, error) {
	room := Room{Variant: previous.Variant}
	if err := tx.QueryRow(ctx, "INSERT INTO rooms (variant) VALUES ($1) RETURNING id::text, slug", room.Variant).Scan(&room.ID, &room.Slug); err != nil {
		return "", err
	}
	seats, err := tx.Exec(ctx, `
		INSERT INTO room_seats (room_id, number, player_id)
		SELECT $1, number, player_id FROM room_seats WHERE room_id = $2 AND NOT is_bot`, room.ID, previous.ID)
	if err != nil {
		return "", err
	}
	if seats.RowsAffected() != roomCapacity {
		return "", ErrHumanRematchUnavailable
	}
	if _, err := tx.Exec(ctx, "UPDATE room_rematches SET status = 'ready', new_room_id = $2 WHERE room_id = $1", previous.ID, room.ID); err != nil {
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

package turnpush

import (
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
)

func TestNoHandoffAfterBotOrFinalMove(t *testing.T) {
	for _, test := range []struct {
		name          string
		bot, finished bool
	}{
		{"bot table", true, false}, {"final scoring", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := Service{queue: make(chan handoff, 1)}
			room := database.Room{YourSeat: 1, Seats: []database.Seat{{Number: 1}, {Number: 2, IsBot: test.bot}}, Game: &database.RoomGame{}}
			room.Game.Turn, room.Game.Finished = 2, test.finished
			service.AfterMove(room, time.Now())
			if len(service.queue) != 0 {
				t.Fatal("queued a turn alert")
			}
		})
	}
}

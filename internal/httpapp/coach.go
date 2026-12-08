package httpapp

import (
	"context"
	"net/http"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

type coachTurn struct {
	MatchID  string `json:"matchId"`
	Revision int    `json:"revision"`
}

func (t coachTurn) valid(w http.ResponseWriter) bool {
	if t.MatchID == "" || t.Revision < 1 {
		problem(w, http.StatusBadRequest, "Send the current match and a positive board revision.")
		return false
	}
	return true
}

type coachRequest struct {
	coachTurn
	Prediction *coachMoveInput `json:"prediction"`
}

type coachMoveInput struct {
	Source *int   `json:"source"`
	Color  string `json:"color"`
	Row    *int   `json:"row"`
}

func (m *coachMoveInput) value() (game.Move, bool) {
	if m == nil || m.Source == nil || m.Color == "" || m.Row == nil {
		return game.Move{}, false
	}
	return game.Move{Source: *m.Source, Color: m.Color, Row: *m.Row}, true
}

func (c coachRequest) move(w http.ResponseWriter) (*game.Move, bool) {
	if !c.valid(w) {
		return nil, false
	}
	if c.Prediction == nil {
		return nil, true
	}
	move, ok := c.Prediction.value()
	if !ok {
		problem(w, http.StatusBadRequest, "A prediction needs a source, color and destination row.")
		return nil, false
	}
	return &move, true
}

func (a *app) liveCoach(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	var input coachRequest
	if !a.readJSON(w, r, &input) {
		return
	}
	move, ok := input.move(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	seat := a.sessionHash(r)
	advice, err := database.GetLiveCoach(ctx, a.db, id, seat, input.MatchID, input.Revision, move)
	if err != nil {
		roomError(w, err)
		return
	}
	var token string
	if a.labs.questions != nil {
		token = a.labs.questions.reveal(id, seat, input.coachTurn, move, advice.TurnAdvice)
	}
	writeJSON(w, http.StatusOK, struct {
		database.LiveCoach
		ChatToken string `json:"chatToken,omitempty"`
	}{advice, token})
}

func (a *app) botPick(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	var input coachTurn
	if !a.readJSON(w, r, &input) || !input.valid(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	pick, err := database.GetBotPick(ctx, a.db, id, a.sessionHash(r), input.MatchID, input.Revision)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pick)
}

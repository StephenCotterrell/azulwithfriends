package httpapp

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

// QuestionProvider sees only a short board question and the engine's named facts.
type QuestionProvider interface {
	Select(context.Context, string, []coachchat.Fact) (coachchat.Selection, error)
}

type revealedTurn struct {
	room, seat, token string
	coachTurn
	prediction game.Move // A legal move always has a color, even for the center or floor.
	choices    map[game.Move][]coachchat.Fact
	expires    time.Time
}

type coachQuestions struct {
	provider QuestionProvider
	budget   *coachchat.Budget

	mu     sync.Mutex
	recent [8]revealedTurn
	next   int
}

// EnableQuestions is a startup-only opt-in. Even a development Labs instance
// must have exactly one allowed subject before it can offer model questions.
func (l *Labs) EnableQuestions(p QuestionProvider, b *coachchat.Budget) error {
	if l == nil || len(l.allowedUsers) != 1 || p == nil || b == nil {
		return errors.New("questions require private Labs with one invited user, a provider and an attempt budget")
	}
	l.questions = &coachQuestions{provider: p, budget: b}
	return nil
}

func predictionValue(move *game.Move) game.Move {
	if move == nil {
		return game.Move{}
	}
	return *move
}

// Keep the facts from the actual reveal. A browser cannot submit its own
// scoring facts or obtain questions for a move it never revealed.
func (q *coachQuestions) reveal(room string, seat []byte, turn coachTurn, move *game.Move, advice game.TurnAdvice) string {
	choices, err := coachchat.BuildFacts(advice)
	if err != nil {
		return ""
	}
	r := revealedTurn{room: room, seat: string(seat), token: rand.Text(), coachTurn: turn,
		prediction: predictionValue(move), choices: choices, expires: time.Now().Add(15 * time.Minute)}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.recent[q.next] = r
	q.next = (q.next + 1) % len(q.recent)
	return r.token
}

func (q *coachQuestions) facts(room string, seat []byte, turn coachTurn, prediction *game.Move, token string, choice game.Move) []coachchat.Fact {
	if token == "" || len(seat) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, r := range q.recent {
		if r.token == token && r.room == room && r.seat == string(seat) && r.coachTurn == turn &&
			r.prediction == predictionValue(prediction) && time.Now().Before(r.expires) {
			return r.choices[choice]
		}
	}
	return nil
}

func (a *app) askCoach(w http.ResponseWriter, r *http.Request) {
	room := r.PathValue("id")
	if !validRoomKey(room) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	var input struct {
		coachRequest
		Choice    *coachMoveInput `json:"choice"`
		ChatToken string          `json:"chatToken"`
		Question  string          `json:"question"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	move, ok := input.move(w)
	if !ok {
		return
	}
	choice, ok := input.Choice.value()
	if !ok {
		problem(w, http.StatusBadRequest, "Choose a preview move with a source, color and destination row.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	seat := a.sessionHash(r)
	checkTurn := func() error {
		return database.CheckCoachTurn(ctx, a.db, room, seat, input.MatchID, input.Revision)
	}
	if err := checkTurn(); err != nil {
		roomError(w, err)
		return
	}
	q := a.labs.questions
	facts := q.facts(room, seat, input.coachTurn, move, input.ChatToken, choice)
	if len(facts) == 0 {
		problem(w, http.StatusConflict, "Reveal the coach’s pick again for this position.")
		return
	}
	question, ok := coachchat.NormalizeQuestion(input.Question)
	if !ok {
		problem(w, http.StatusBadRequest, "Ask a short question about these tiles, scores, lines or the bot reply.")
		return
	}
	if ctx.Err() != nil {
		return
	}
	reservation, err := q.budget.Reserve()
	if err != nil {
		if errors.Is(err, coachchat.ErrBudgetBusy) || errors.Is(err, coachchat.ErrBudgetExhausted) {
			problem(w, http.StatusTooManyRequests, "The question budget is busy or exhausted. You can still use the coach’s comparison.")
		} else {
			problem(w, http.StatusServiceUnavailable, "Questions are unavailable. The coach’s comparison is still available.")
		}
		return
	}
	// A panic, canceled transport or ambiguous response cannot release an
	// unaccounted attempt. Definitive provider responses always cost one slot.
	defer reservation.Abandon()
	// After dispatch, let the bounded response finish even if the player
	// closes the panel. A navigation alone need not strand an attempt.
	dispatchCtx, cancelDispatch := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelDispatch()
	selection, providerErr := q.provider.Select(dispatchCtx, question, slices.Clone(facts))
	if errors.Is(providerErr, coachchat.ErrProviderUncertain) {
		problem(w, http.StatusServiceUnavailable, "Questions are unavailable. The coach’s comparison is still available.")
		return
	}
	finishErr := reservation.Finish()
	if finishErr != nil || providerErr != nil {
		problem(w, http.StatusServiceUnavailable, "Questions are unavailable. The coach’s comparison is still available.")
		return
	}
	identity, ok := a.labs.auth.Verify(r)
	if !ok || !a.labs.allowedUsers[identity.Subject] {
		problem(w, http.StatusUnauthorized, "Sign in again to see this answer.")
		return
	}
	if err := checkTurn(); err != nil {
		roomError(w, err)
		return
	}
	answer, err := coachchat.RenderAnswer(facts, selection)
	if err != nil {
		problem(w, http.StatusBadGateway, "The answer could not be grounded in this move.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		coachTurn
		Choice     game.Move `json:"choice"`
		Statements []string  `json:"statements"`
	}{input.coachTurn, choice, answer})
}

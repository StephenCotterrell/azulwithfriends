package httpapp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachexplain"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

type stagedExplainer interface {
	Explain(context.Context, []game.StagedCoachFact) ([]string, error)
}

// EnableStagedExplanations is a startup-only opt-in. NewLabs already requires
// a loopback game origin for test Clerk instances.
func (l *Labs) EnableStagedExplanations(p stagedExplainer) error {
	if l == nil || p == nil || l.explainer != nil || !strings.HasPrefix(l.auth.PublishableKey(), "pk_test_") || len(l.allowedUsers) != 1 {
		return errors.New("staged explanations require a single-user development Labs instance")
	}
	l.explainer = p
	return nil
}

func (l *Labs) explanationAvailable() bool {
	if remaining, ok := l.explainer.(interface{ Available() bool }); ok {
		return remaining.Available()
	}
	return l.explainer != nil
}

func (a *app) stagedPosition(w http.ResponseWriter, r *http.Request, turn coachTurn) (game.Table, bool) {
	id := r.PathValue("id")
	if !validRoomKey(id) || !validArchivedMatch(turn.MatchID) {
		roomError(w, pgx.ErrNoRows)
		return game.Table{}, false
	}
	table, err := database.GetStagedCoachPosition(r.Context(), a.db, id, a.sessionHash(r), turn.MatchID, turn.Revision, privateCoachIdentity(r))
	if err != nil {
		roomError(w, err)
		return game.Table{}, false
	}
	return table, true
}

func (a *app) stagedCapability(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	revision, err := strconv.Atoi(q.Get("revision"))
	if err != nil || revision < 1 {
		problem(w, http.StatusBadRequest, "Send a positive board revision.")
		return
	}
	turn := coachTurn{MatchID: q.Get("matchId"), Revision: revision}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, ok := a.stagedPosition(w, r.WithContext(ctx), turn); ok {
		writeJSON(w, http.StatusOK, turn)
	}
}

type stageInput struct {
	coachTurn
	Move struct {
		Source *int   `json:"source"`
		Color  string `json:"color"`
		Row    *int   `json:"row"`
	} `json:"move"`
	Receipt string `json:"receipt,omitempty"`
}

func (a *app) readStage(w http.ResponseWriter, r *http.Request) (stagedDraft, string, bool) {
	var input stageInput
	if !a.readJSON(w, r, &input) || !input.valid(w) {
		return stagedDraft{}, "", false
	}
	if input.Move.Source == nil || input.Move.Color == "" || input.Move.Row == nil {
		problem(w, http.StatusBadRequest, "Choose a source, color and destination row.")
		return stagedDraft{}, "", false
	}
	draft := stagedDraft{
		coachTurn: input.coachTurn, owner: privateCoachIdentity(r), sessionHash: string(a.sessionHash(r)),
		move: game.Move{Source: *input.Move.Source, Color: input.Move.Color, Row: *input.Move.Row},
	}
	return draft, input.Receipt, true
}

func analyzeStage(w http.ResponseWriter, table game.Table, move game.Move) (game.StagedDraftAnalysis, bool) {
	report, err := game.AnalyzeStagedClassicDraft(table, move)
	if err != nil {
		roomError(w, database.ErrIllegalMove)
		return game.StagedDraftAnalysis{}, false
	}
	return report, true
}

func (a *app) stageDraft(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	draft, _, ok := a.readStage(w, r)
	if !ok {
		return
	}
	table, ok := a.stagedPosition(w, r, draft.coachTurn)
	if !ok {
		return
	}
	report, ok := analyzeStage(w, table, draft.move)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		coachTurn
		game.StagedDraftAnalysis
		Receipt              string `json:"receipt"`
		ExplanationAvailable bool   `json:"explanationAvailable"`
	}{draft.coachTurn, report, a.labs.stages.issue(draft), a.labs.explanationAvailable()})
}

func (a *app) validStage(w http.ResponseWriter, receipt string, draft stagedDraft, reserve bool) bool {
	if !a.labs.stages.accepts(receipt, draft, reserve) {
		problem(w, http.StatusConflict, "Review this draft again to continue.")
		return false
	}
	return true
}

func (a *app) keepStagedDraft(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	draft, receipt, ok := a.readStage(w, r)
	if !ok {
		return
	}
	if _, ok := a.stagedPosition(w, r, draft.coachTurn); !ok || !a.validStage(w, receipt, draft, false) {
		return
	}
	started := time.Now()
	room, err := database.KeepStagedMove(ctx, a.db, r.PathValue("id"), a.sessionHash(r), draft.MatchID, draft.Revision, draft.move, draft.owner)
	if err != nil {
		roomError(w, err)
		return
	}
	a.push.AfterMove(room, started)
	a.wakeClockWorker(room)
	writeJSON(w, http.StatusOK, room)
}

func (a *app) explainStagedDraft(w http.ResponseWriter, r *http.Request) {
	if a.labs.explainer == nil {
		problem(w, http.StatusNotFound, "Move explanations are unavailable.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	draft, receipt, ok := a.readStage(w, r)
	if !ok {
		return
	}
	table, ok := a.stagedPosition(w, r, draft.coachTurn)
	if !ok || !a.validStage(w, receipt, draft, false) {
		return
	}
	report, ok := analyzeStage(w, table, draft.move)
	if !ok {
		return
	}
	// Check current owner, seat and board immediately before dispatch and again
	// after a potentially slow result. A newer selection also supersedes this one.
	if !a.canExplainStage(w, r, receipt, draft, true) {
		return
	}
	ids, err := a.labs.explainer.Explain(ctx, slices.Clone(report.Facts))
	if !a.canExplainStage(w, r, receipt, draft, false) {
		return
	}
	if errors.Is(err, coachexplain.ErrSpent) {
		problem(w, http.StatusTooManyRequests, "The explanation allowance has been used.")
		return
	}
	statements := selectedStageFacts(report.Facts, ids)
	if err != nil || len(statements) == 0 {
		problem(w, http.StatusServiceUnavailable, "The move explanation is unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		coachTurn
		Move       game.Move `json:"move"`
		Statements []string  `json:"statements"`
	}{draft.coachTurn, draft.move, statements})
}

func (a *app) canExplainStage(w http.ResponseWriter, r *http.Request, receipt string, draft stagedDraft, reserve bool) bool {
	id, ok := a.labs.auth.Verify(r)
	if !ok || id.Subject != draft.owner.Subject || id.Issuer != draft.owner.Issuer || !a.labs.allowedUsers[id.Subject] {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Labs"`)
		problem(w, http.StatusUnauthorized, "Sign in to continue.")
		return false
	}
	_, ok = a.stagedPosition(w, r, draft.coachTurn)
	return ok && a.validStage(w, receipt, draft, reserve)
}

func selectedStageFacts(facts []game.StagedCoachFact, ids []string) []string {
	if len(ids) < 1 || len(ids) > 3 {
		return nil
	}
	statements := make([]string, 0, len(ids))
	for n, id := range ids {
		if slices.Contains(ids[:n], id) {
			return nil
		}
		i := slices.IndexFunc(facts, func(f game.StagedCoachFact) bool { return f.ID == id })
		if i < 0 {
			return nil
		}
		statements = append(statements, facts[i].Text)
	}
	return statements
}

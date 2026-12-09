package httpapp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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

// Only the account-practice mux supplies a practice identity. Each namespace
// checks its own database enrollment and keeps receipts in a separate store.
type stageAccess struct {
	owner    database.VerifiedHistoryIdentity
	seat     []byte
	receipts *stageReceipts
	practice bool
}

func (a *app) stageAccess(r *http.Request) stageAccess {
	if owner, ok := practiceIdentity(r); ok {
		return stageAccess{owner: owner, seat: a.practiceSeat(r), receipts: &a.practice.stages, practice: true}
	}
	return stageAccess{owner: privateCoachIdentity(r), seat: a.sessionHash(r), receipts: &a.labs.stages}
}

func (a *app) stagedPosition(w http.ResponseWriter, r *http.Request, turn coachTurn) (game.Table, bool) {
	id := r.PathValue("id")
	if !validRoomKey(id) || !validArchivedMatch(turn.MatchID) {
		roomError(w, pgx.ErrNoRows)
		return game.Table{}, false
	}
	access := a.stageAccess(r)
	position := database.GetStagedCoachPosition
	if access.practice {
		position = database.GetPracticePosition
	}
	table, err := position(r.Context(), a.db, id, access.seat, turn.MatchID, turn.Revision, access.owner)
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
	if !a.readJSON(w, r, &input) {
		return stagedDraft{}, "", false
	}
	draft, ok := input.boundDraft(w, a.stageAccess(r))
	return draft, input.Receipt, ok
}

func (input stageInput) boundDraft(w http.ResponseWriter, access stageAccess) (stagedDraft, bool) {
	if !input.valid(w) {
		return stagedDraft{}, false
	}
	if input.Move.Source == nil || input.Move.Color == "" || input.Move.Row == nil {
		problem(w, http.StatusBadRequest, "Choose a source, color and destination row.")
		return stagedDraft{}, false
	}
	draft := stagedDraft{
		coachTurn: input.coachTurn, owner: access.owner, sessionHash: string(access.seat),
		move: game.Move{Source: *input.Move.Source, Color: input.Move.Color, Row: *input.Move.Row},
	}
	return draft, true
}

func analyzeStage(w http.ResponseWriter, table game.Table, move game.Move) (game.StagedDraftAnalysis, bool) {
	report, err := game.AnalyzeStagedClassicDraft(table, move)
	if err != nil {
		roomError(w, database.ErrIllegalMove)
		return game.StagedDraftAnalysis{}, false
	}
	report.Lessons = distinctStageLessons(report)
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
	access := a.stageAccess(r)
	writeJSON(w, http.StatusOK, struct {
		coachTurn
		game.StagedDraftAnalysis
		Receipt              string `json:"receipt"`
		ExplanationAvailable bool   `json:"explanationAvailable"`
		QuestionsAvailable   bool   `json:"questionsAvailable,omitempty"`
	}{
		coachTurn: draft.coachTurn, StagedDraftAnalysis: report, Receipt: access.receipts.issue(draft),
		ExplanationAvailable: !access.practice && len(report.Lessons) >= 2 && a.labs.explanationAvailable(),
		QuestionsAvailable:   access.practice && a.offerPracticeQuestion(ctx, draft, report),
	})
}

func (s *stageReceipts) validStage(w http.ResponseWriter, receipt string, draft stagedDraft, reserve bool) bool {
	if !s.accepts(receipt, draft, reserve) {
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
	access := a.stageAccess(r)
	if _, ok := a.stagedPosition(w, r, draft.coachTurn); !ok || !access.receipts.validStage(w, receipt, draft, false) {
		return
	}
	started := time.Now()
	keep := database.KeepStagedMove
	if access.practice {
		keep = database.PlayPracticeMove
	}
	room, err := keep(ctx, a.db, r.PathValue("id"), access.seat, draft.MatchID, draft.Revision, draft.move, draft.owner)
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
	if !ok || !a.labs.stages.validStage(w, receipt, draft, false) {
		return
	}
	report, ok := analyzeStage(w, table, draft.move)
	if !ok {
		return
	}
	if len(report.Lessons) < 2 {
		problem(w, http.StatusConflict, "This draft has no additional lesson for AI to choose.")
		return
	}
	// Check current owner, seat and board immediately before dispatch and again
	// after a potentially slow result. A newer selection also supersedes this one.
	if !a.canExplainStage(w, r, receipt, draft, true) {
		return
	}
	ids, err := a.labs.explainer.Explain(ctx, slices.Clone(report.Lessons))
	if !a.canExplainStage(w, r, receipt, draft, false) {
		return
	}
	if errors.Is(err, coachexplain.ErrSpent) {
		problem(w, http.StatusTooManyRequests, "The explanation allowance has been used.")
		return
	}
	statements := selectedStageLesson(report.Lessons, ids)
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
	return ok && a.labs.stages.validStage(w, receipt, draft, reserve)
}

// Keep the HTTP contract closed to lessons authored for this exact analysis.
// Exclude duplicates even when differences are only casing, punctuation or
// spacing, and exclude a base statement repeated inside a longer explanation.
func distinctStageLessons(report game.StagedDraftAnalysis) []game.StagedCoachFact {
	normalize := func(s string) string {
		words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
		return strings.Join(words, " ")
	}
	base := make([]string, 0, len(report.Facts))
	for _, fact := range report.Facts {
		if line := normalize(fact.Text); line != "" {
			base = append(base, " "+line+" ")
		}
	}
	ids := make(map[string]int)
	for _, lesson := range report.Lessons {
		ids[lesson.ID]++
	}
	var choices []game.StagedCoachFact
	seen := make(map[string]bool)
	for _, lesson := range report.Lessons {
		line := normalize(lesson.Text)
		if !game.IsStagedLessonID(lesson.ID) || ids[lesson.ID] != 1 || line == "" || seen[line] {
			continue
		}
		padded := " " + line + " "
		if slices.ContainsFunc(base, func(b string) bool { return strings.Contains(padded, b) || strings.Contains(b, padded) }) {
			continue
		}
		seen[line] = true
		choices = append(choices, lesson)
	}
	return choices
}

func selectedStageLesson(lessons []game.StagedCoachFact, ids []string) []string {
	if len(ids) != 1 || !game.IsStagedLessonID(ids[0]) {
		return nil
	}
	for _, lesson := range lessons {
		if lesson.ID == ids[0] {
			return []string{lesson.Text}
		}
	}
	return nil
}

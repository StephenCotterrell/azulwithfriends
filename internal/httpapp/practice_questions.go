package httpapp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

// The selector receives game facts and a normalized game question. It has no
// access to the request, the board, the account, or the quota store.
type PracticeQuestionProvider interface {
	Select(context.Context, string, []coachchat.Fact) (coachchat.Selection, error)
}

type PracticeQuestions struct {
	provider PracticeQuestionProvider
	allowed  map[string]bool
	limits   database.PracticeQuestionLimits
}

func NewPracticeQuestions(userIDs string, provider PracticeQuestionProvider, limits database.PracticeQuestionLimits) (*PracticeQuestions, error) {
	if provider == nil || !limits.Valid() {
		return nil, errors.New("practice questions require a provider and bounded global and account attempt limits")
	}
	allowed := make(map[string]bool)
	for part := range strings.SplitSeq(userIDs, ",") {
		id := strings.TrimSpace(part)
		if !clerkUserID.MatchString(id) || allowed[id] || len(allowed) == 2 {
			return nil, errors.New("practice questions require one or two distinct Clerk user IDs")
		}
		allowed[id] = true
	}
	return &PracticeQuestions{provider: provider, allowed: allowed, limits: limits}, nil
}

// An error looking up the optional budget only removes the question control.
// Staging and the deterministic lesson have already succeeded.
func (a *app) offerPracticeQuestion(ctx context.Context, draft stagedDraft, report game.StagedDraftAnalysis) bool {
	q := a.practice.questions
	if q == nil || !q.allowed[draft.owner.Subject] || len(report.Lessons) == 0 {
		return false
	}
	if _, err := coachchat.BuildFacts(report); err != nil {
		return false
	}
	lookup, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	available, err := database.PracticeQuestionAvailable(lookup, a.db, draft.owner, draft.MatchID, draft.Revision, q.limits)
	return err == nil && available
}

const questionUnavailable = "The paid question is unavailable. You can still use the free draft review."

func (a *app) askPracticeQuestion(w http.ResponseWriter, r *http.Request) {
	q := a.practice.questions
	owner, ok := practiceIdentity(r)
	if !ok || q == nil || !q.allowed[owner.Subject] {
		problem(w, http.StatusNotFound, questionUnavailable)
		return
	}
	var input struct {
		stageInput
		Question string `json:"question"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	access := a.stageAccess(r)
	draft, ok := input.boundDraft(w, access)
	if !ok {
		return
	}
	table, ok := a.stagedPosition(w, r, draft.coachTurn)
	if !ok || !access.receipts.validStage(w, input.Receipt, draft, false) {
		return
	}
	report, ok := analyzeStage(w, table, draft.move)
	if !ok {
		return
	}
	if len(report.Lessons) == 0 {
		problem(w, http.StatusConflict, "This draft has no further coaching lesson.")
		return
	}
	question, ok := coachchat.NormalizeStagedQuestion(input.Question, report)
	if !ok {
		problem(w, http.StatusBadRequest, "Choose a short question about this move and its scoring.")
		return
	}
	facts, err := coachchat.BuildFacts(report)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, questionUnavailable)
		return
	}
	facts = coachchat.QuestionFacts(question, facts)
	if len(facts) == 0 {
		writePracticeAnswer(w, draft, []string{})
		return
	}
	ctx := r.Context()
	attempt, err := database.ReservePracticeQuestion(ctx, a.db, r.PathValue("id"), access.seat, owner, draft.MatchID, draft.Revision, draft.move, q.limits)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrPracticeQuestionDuplicate):
			problem(w, http.StatusConflict, "This turn already used its paid question.")
		case errors.Is(err, database.ErrPracticeQuestionBusy), errors.Is(err, database.ErrPracticeQuestionQuota):
			problem(w, http.StatusTooManyRequests, "The paid question allowance is busy or exhausted. Free review is available.")
		default:
			roomError(w, err)
		}
		return
	}
	// A reservation permanently counts as an attempt. Only a definitely unsent
	// request or a definitive provider reply releases the global in-flight slot.
	finish := func() error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		return attempt.Finish(cleanup)
	}
	current := func(reserveReceipt bool) bool {
		id, ok := a.clerk.Verify(r)
		if !ok || id.Subject != owner.Subject || id.Issuer != owner.Issuer {
			w.Header().Set("WWW-Authenticate", `Bearer realm="My Games"`)
			problem(w, http.StatusUnauthorized, "Sign in again to use this question.")
			return false
		}
		_, ok = a.stagedPosition(w, r, draft.coachTurn)
		return ok && access.receipts.validStage(w, input.Receipt, draft, reserveReceipt)
	}
	if !current(true) || ctx.Err() != nil {
		_ = finish()
		return
	}
	// The authorized attempt has begun. Let a bounded reply settle even if
	// the tab closes, and keep all HTTP and identity context out of transport.
	dispatch, cancelDispatch := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelDispatch()
	selection, providerErr := q.provider.Select(dispatch, question, slices.Clone(facts))
	if errors.Is(providerErr, coachchat.ErrProviderUncertain) {
		problem(w, http.StatusServiceUnavailable, questionUnavailable)
		return
	}
	if err := finish(); err != nil || providerErr != nil {
		problem(w, http.StatusServiceUnavailable, questionUnavailable)
		return
	}
	if !current(false) {
		return
	}
	statements, err := coachchat.RenderAnswer(facts, selection)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, questionUnavailable)
		return
	}
	writePracticeAnswer(w, draft, statements)
}

func writePracticeAnswer(w http.ResponseWriter, draft stagedDraft, statements []string) {
	writeJSON(w, http.StatusOK, struct {
		coachTurn
		Move       game.Move `json:"move"`
		Statements []string  `json:"statements"`
	}{draft.coachTurn, draft.move, statements})
}

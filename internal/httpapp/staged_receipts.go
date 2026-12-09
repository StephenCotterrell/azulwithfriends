package httpapp

import (
	"crypto/rand"
	"sync"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

// A stage is temporary and local to this server. Room progress, bot replies
// and Undo continue to exist only in the normal database draft transaction.
type stagedDraft struct {
	coachTurn
	move        game.Move
	owner       database.VerifiedHistoryIdentity
	sessionHash string
}

type stageReceipt struct {
	stagedDraft
	expires time.Time
	asked   bool
}

const stageLifetime = 10 * time.Minute
const maxStages = 128

type stageReceipts struct {
	mu      sync.Mutex
	entries map[string]stageReceipt
}

func (s *stageReceipts) issue(draft stagedDraft) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.entries == nil {
		s.entries = make(map[string]stageReceipt)
	}
	var oldest string
	var firstExpiry time.Time
	for token, entry := range s.entries {
		if !now.Before(entry.expires) || entry.owner == draft.owner && entry.sessionHash == draft.sessionHash && entry.MatchID == draft.MatchID {
			delete(s.entries, token)
			continue
		}
		if oldest == "" || entry.expires.Before(firstExpiry) {
			oldest, firstExpiry = token, entry.expires
		}
	}
	if len(s.entries) >= maxStages {
		delete(s.entries, oldest)
	}
	token := rand.Text()
	s.entries[token] = stageReceipt{stagedDraft: draft, expires: now.Add(stageLifetime)}
	return token
}

// Reserving an explanation is atomic and irreversible, even if a request is
// canceled. Keep may independently use the same receipt and the normal board CAS.
func (s *stageReceipts) accepts(token string, draft stagedDraft, reserveExplanation bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[token]
	if !ok || entry.stagedDraft != draft || !time.Now().Before(entry.expires) {
		return false
	}
	if reserveExplanation {
		if entry.asked {
			return false
		}
		entry.asked = true
		s.entries[token] = entry
	}
	return true
}

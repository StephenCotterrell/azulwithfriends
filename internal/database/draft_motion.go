package database

import "github.com/StephenCotterrell/azulwithfriends/internal/game"

// DraftMotion accompanies the direct response to an accepted draft. The room's
// game is the final position. Intermediate positions are presentation-only.
type DraftMotion struct {
	FromRevision int             `json:"fromRevision"`
	Intermediate []DraftPosition `json:"intermediate"`
}

type DraftPosition struct {
	MatchID  string `json:"matchId"`
	Revision int    `json:"revision"`
	game.Table
}

func (h historyWrite) draftMotion(previousRevision int, final *RoomGame) *DraftMotion {
	if h.before == nil || final.Finished || final.Round != h.before.Round ||
		len(h.events) == 0 || len(h.events) != final.Revision-previousRevision {
		return nil
	}
	for _, event := range h.events {
		if event.Kind != "draft" || event.Table.Round != h.before.Round || event.Table.Finished {
			return nil
		}
	}
	intermediate := make([]DraftPosition, len(h.events)-1)
	for i := range intermediate {
		intermediate[i] = DraftPosition{
			MatchID: final.MatchID, Revision: previousRevision + i + 1, Table: h.events[i].Table,
		}
	}
	return &DraftMotion{FromRevision: previousRevision, Intermediate: intermediate}
}

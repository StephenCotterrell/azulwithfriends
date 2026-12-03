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

// Only the write that started this match carries its public opening deal.
// Reads and idempotent retries return the current playable room.
func (h historyWrite) botOpening(previousRevision int, final *RoomGame) *DraftPosition {
	if h.before != nil || len(h.events) != 2 || h.events[0].Kind != "opening" || h.events[1].Kind != "draft" ||
		final.Revision != previousRevision+2 || final.Round != 1 || final.Finished || final.LastMove == nil || final.LastMove.Seat != 2 {
		return nil
	}
	return &DraftPosition{MatchID: final.MatchID, Revision: previousRevision + 1, Table: h.events[0].Table}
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

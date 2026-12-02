package game

import (
	"math"

	"github.com/tiennm99dev/mtplay/internal/player"
)

// kFactor is how far one game can move a rating.
const kFactor = 32

// updateRatings applies a standard Elo update to a two-player game.
// winnerID "" is a draw. Games with another player count are not rated.
func updateRatings(players []*player.Player, winnerID string) {
	if len(players) != 2 {
		return
	}
	a, b := players[0], players[1]
	ra, rb := float64(a.Elo()), float64(b.Elo())
	expectedA := 1 / (1 + math.Pow(10, (rb-ra)/400))

	scoreA := 0.5
	switch winnerID {
	case a.ID:
		scoreA = 1
	case b.ID:
		scoreA = 0
	}
	delta := kFactor * (scoreA - expectedA)
	a.SetElo(clampRating(ra + delta))
	b.SetElo(clampRating(rb - delta))
}

func clampRating(r float64) int32 {
	r = math.Round(r)
	if r < 0 {
		return 0
	}
	if r > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(r)
}

// Package nim is a minimal reference Game: players take turns removing 1-3
// stones from one pile, and whoever takes the last stone wins. It shows how
// to plug rules into the framework and is the server's default game until a
// real one replaces it.
package nim

import (
	"encoding/json"
	"errors"

	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

const (
	// StartPile is the number of stones at the start.
	StartPile = 21
	// MaxTake is the most stones one move may take.
	MaxTake = 3
	// ActionTake is the only accepted action type. Data is one byte: the
	// number of stones to take.
	ActionTake = "take"
)

// ErrInvalidMove rejects a malformed or illegal move.
var ErrInvalidMove = errors.New("invalid move: take 1-3 stones, at most the pile size")

// State is the JSON document sent in GameState.state.
type State struct {
	Pile     int    `json:"pile"`
	LastBy   string `json:"lastBy,omitempty"`
	LastTake int    `json:"lastTake,omitempty"`
}

type nim struct {
	state State
}

// New is a game.Factory for Nim.
func New(_ []string) game.Game {
	return &nim{state: State{Pile: StartPile}}
}

var _ game.Factory = New

func (n *nim) Apply(playerID string, action *pb.GameAction) error {
	if action.GetActionType() != ActionTake || len(action.GetData()) != 1 {
		return ErrInvalidMove
	}
	take := int(action.GetData()[0])
	if take < 1 || take > MaxTake || take > n.state.Pile {
		return ErrInvalidMove
	}
	n.state.Pile -= take
	n.state.LastBy = playerID
	n.state.LastTake = take
	return nil
}

func (n *nim) State() []byte {
	data, _ := json.Marshal(n.state)
	return data
}

func (n *nim) Result() (bool, string, string) {
	if n.state.Pile > 0 {
		return false, "", ""
	}
	return true, n.state.LastBy, "took the last stone"
}

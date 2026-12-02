// Package tictactoe is the game rules of the template: two players take
// turns placing their mark on a 3x3 board, and three in a row wins.
//
// It implements game.Game, so the framework's sessions handle matching,
// turn order, disconnects and ratings; this package only validates moves
// and decides the result.
package tictactoe

import (
	"encoding/json"
	"errors"

	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

const (
	// Size is the number of cells on the board, indexed 0-8 row by row.
	Size = 9
	// ActionPlace is the only accepted action type. Data is one byte: the
	// cell index.
	ActionPlace = "place"

	// ReasonWin and ReasonDraw are the GameOver reasons.
	ReasonWin  = "three in a row"
	ReasonDraw = "board full"
)

var (
	// ErrInvalidMove rejects a malformed action or a cell outside the board.
	ErrInvalidMove = errors.New("invalid move: place on a cell 0-8")
	// ErrOccupied rejects a move onto a cell that already has a mark.
	ErrOccupied = errors.New("cell is already taken")
	// ErrNotYourTurn rejects a move by the player who is not next. The
	// session already enforces turn order; the rules check it too so they
	// are correct on their own.
	ErrNotYourTurn = errors.New("not your turn")
	// ErrGameOver rejects any move after the game has ended.
	ErrGameOver = errors.New("game is over")
)

// Lines lists every winning line: three rows, three columns, two diagonals.
var Lines = [8][3]int{
	{0, 1, 2}, {3, 4, 5}, {6, 7, 8},
	{0, 3, 6}, {1, 4, 7}, {2, 5, 8},
	{0, 4, 8}, {2, 4, 6},
}

// State is the JSON document sent in GameState.state.
//
// Board holds 0 for an empty cell, 1 for the first player's mark (X) and 2
// for the second player's (O). Players lists the player ids for marks 1 and
// 2. WinLine is the winning line once someone has won.
type State struct {
	Board   [Size]int `json:"board"`
	Players []string  `json:"players"`
	WinLine []int     `json:"winLine,omitempty"`
}

type ticTacToe struct {
	state State
	moves int
}

// New is a game.Factory: playerIDs[0] plays X and moves first.
func New(playerIDs []string) game.Game {
	return &ticTacToe{state: State{Players: append([]string(nil), playerIDs...)}}
}

var _ game.Factory = New

// Apply places the mover's mark on the cell in action.Data[0].
func (t *ticTacToe) Apply(playerID string, action *pb.GameAction) error {
	if over, _, _ := t.Result(); over {
		return ErrGameOver
	}
	if len(t.state.Players) != 2 || t.state.Players[t.moves%2] != playerID {
		return ErrNotYourTurn
	}
	if action.GetActionType() != ActionPlace || len(action.GetData()) != 1 {
		return ErrInvalidMove
	}
	cell := int(action.GetData()[0])
	if cell >= Size {
		return ErrInvalidMove
	}
	if t.state.Board[cell] != 0 {
		return ErrOccupied
	}
	t.state.Board[cell] = t.moves%2 + 1
	t.moves++
	if line := t.winLine(); line != nil {
		t.state.WinLine = line
	}
	return nil
}

// State returns the board as JSON.
func (t *ticTacToe) State() []byte {
	data, _ := json.Marshal(t.state)
	return data
}

// Result reports a win once a line is complete and a draw on a full board.
func (t *ticTacToe) Result() (bool, string, string) {
	if line := t.state.WinLine; line != nil {
		return true, t.state.Players[t.state.Board[line[0]]-1], ReasonWin
	}
	if t.moves == Size {
		return true, "", ReasonDraw
	}
	return false, "", ""
}

func (t *ticTacToe) winLine() []int {
	b := t.state.Board
	for _, l := range Lines {
		if b[l[0]] != 0 && b[l[0]] == b[l[1]] && b[l[1]] == b[l[2]] {
			return []int{l[0], l[1], l[2]}
		}
	}
	return nil
}

package tictactoe

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/tiennm99dev/mtplay/pkg/pb"
)

var ids = []string{"x", "o"}

func place(cell byte) *pb.GameAction {
	return &pb.GameAction{ActionType: ActionPlace, Data: []byte{cell}}
}

// play applies cells in turn order, starting with X, and fails on any error.
func play(t *testing.T, cells ...byte) *ticTacToe {
	t.Helper()
	g := New(ids).(*ticTacToe)
	for i, c := range cells {
		if err := g.Apply(ids[i%2], place(c)); err != nil {
			t.Fatalf("move %d (cell %d): %v", i, c, err)
		}
	}
	return g
}

func state(t *testing.T, g *ticTacToe) State {
	t.Helper()
	var st State
	if err := json.Unmarshal(g.State(), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestEveryLineWinsForEitherPlayer(t *testing.T) {
	for _, line := range Lines {
		// Filler cells for the other player: any two cells off the line that
		// do not complete a line of their own.
		var others []byte
		for c := byte(0); c < Size && len(others) < 2; c++ {
			if c != byte(line[0]) && c != byte(line[1]) && c != byte(line[2]) {
				others = append(others, c)
			}
		}
		for winner := 0; winner < 2; winner++ {
			t.Run(fmt.Sprintf("%v/%s", line, ids[winner]), func(t *testing.T) {
				var moves []byte
				if winner == 1 {
					// O wins: X plays a cell off the line first, and a third
					// filler cell keeps X from completing a line.
					fillers := offLineNoWin(line)
					moves = []byte{fillers[0], byte(line[0]), fillers[1], byte(line[1]), fillers[2], byte(line[2])}
				} else {
					moves = []byte{byte(line[0]), others[0], byte(line[1]), others[1], byte(line[2])}
				}
				g := play(t, moves...)
				over, who, reason := g.Result()
				if !over || who != ids[winner] || reason != ReasonWin {
					t.Fatalf("got over=%v winner=%q reason=%q", over, who, reason)
				}
				if got := state(t, g).WinLine; !reflect.DeepEqual(got, line[:]) {
					t.Fatalf("winLine %v, want %v", got, line)
				}
			})
		}
	}
}

// offLineNoWin returns three cells off line that do not form a line.
func offLineNoWin(line [3]int) []byte {
	on := map[int]bool{line[0]: true, line[1]: true, line[2]: true}
	var free []int
	for c := 0; c < Size; c++ {
		if !on[c] {
			free = append(free, c)
		}
	}
	for i := 0; i < len(free); i++ {
		for j := i + 1; j < len(free); j++ {
			for k := j + 1; k < len(free); k++ {
				if !isLine(free[i], free[j], free[k]) {
					return []byte{byte(free[i]), byte(free[j]), byte(free[k])}
				}
			}
		}
	}
	panic("no filler cells")
}

func isLine(a, b, c int) bool {
	for _, l := range Lines {
		set := map[int]bool{l[0]: true, l[1]: true, l[2]: true}
		if set[a] && set[b] && set[c] {
			return true
		}
	}
	return false
}

func TestDraw(t *testing.T) {
	// X O X
	// X O O
	// O X X
	g := play(t, 0, 1, 2, 4, 3, 5, 7, 6, 8)
	over, winner, reason := g.Result()
	if !over || winner != "" || reason != ReasonDraw {
		t.Fatalf("got over=%v winner=%q reason=%q", over, winner, reason)
	}
	if st := state(t, g); st.WinLine != nil {
		t.Fatalf("draw has no win line, got %v", st.WinLine)
	}
}

func TestWinOnLastCellIsNotADraw(t *testing.T) {
	// X O X
	// O X O
	// O X X  <- X's ninth move fills the board and completes the diagonal
	g := play(t, 0, 1, 2, 6, 4, 3, 7, 5, 8)
	over, winner, reason := g.Result()
	if !over || winner != "x" || reason != ReasonWin {
		t.Fatalf("got over=%v winner=%q reason=%q", over, winner, reason)
	}
}

func TestInvalidMoves(t *testing.T) {
	bad := map[string]*pb.GameAction{
		"wrong type":   {ActionType: "take", Data: []byte{0}},
		"no data":      {ActionType: ActionPlace},
		"two bytes":    {ActionType: ActionPlace, Data: []byte{0, 1}},
		"out of range": place(Size),
		"far out":      place(255),
	}
	for name, a := range bad {
		g := New(ids)
		if err := g.Apply("x", a); !errors.Is(err, ErrInvalidMove) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
	if err := New(ids).Apply("x", nil); !errors.Is(err, ErrInvalidMove) {
		t.Fatalf("nil action: got %v", err)
	}
}

func TestOccupiedCell(t *testing.T) {
	g := play(t, 4)
	if err := g.Apply("o", place(4)); !errors.Is(err, ErrOccupied) {
		t.Fatalf("got %v", err)
	}
	// The rejected move leaves O to move.
	if err := g.Apply("o", place(0)); err != nil {
		t.Fatal(err)
	}
}

func TestOutOfTurn(t *testing.T) {
	g := New(ids)
	if err := g.Apply("o", place(0)); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("O first: got %v", err)
	}
	if err := g.Apply("x", place(0)); err != nil {
		t.Fatal(err)
	}
	if err := g.Apply("x", place(1)); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("X twice: got %v", err)
	}
	if err := g.Apply("stranger", place(1)); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("stranger: got %v", err)
	}
}

func TestNoMovesAfterGameOver(t *testing.T) {
	g := play(t, 0, 3, 1, 4, 2)
	if err := g.Apply("o", place(8)); !errors.Is(err, ErrGameOver) {
		t.Fatalf("got %v", err)
	}
}

func TestStateJSON(t *testing.T) {
	g := play(t, 4, 0)
	st := state(t, g)
	want := State{Board: [Size]int{2, 0, 0, 0, 1, 0, 0, 0, 0}, Players: ids}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("got %+v, want %+v", st, want)
	}
	if over, _, _ := g.Result(); over {
		t.Fatal("game should still be running")
	}
}

func TestNewCopiesPlayerIDs(t *testing.T) {
	in := []string{"x", "o"}
	g := New(in)
	in[0] = "changed"
	if err := g.Apply("x", place(0)); err != nil {
		t.Fatalf("factory must not alias the caller's slice: %v", err)
	}
}

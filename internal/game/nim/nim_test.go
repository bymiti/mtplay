package nim

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/tiennm99dev/mtplay/pkg/pb"
)

func TestApplyRejectsInvalidMoves(t *testing.T) {
	g := New([]string{"a", "b"})
	bad := []*pb.GameAction{
		{ActionType: "jump", Data: []byte{1}},
		{ActionType: ActionTake},
		{ActionType: ActionTake, Data: []byte{1, 2}},
		{ActionType: ActionTake, Data: []byte{0}},
		{ActionType: ActionTake, Data: []byte{MaxTake + 1}},
	}
	for _, a := range bad {
		if err := g.Apply("a", a); !errors.Is(err, ErrInvalidMove) {
			t.Fatalf("%v: got %v", a, err)
		}
	}
}

func TestCannotTakeMoreThanPile(t *testing.T) {
	g := &nim{state: State{Pile: 2}}
	if err := g.Apply("a", &pb.GameAction{ActionType: ActionTake, Data: []byte{3}}); !errors.Is(err, ErrInvalidMove) {
		t.Fatalf("got %v", err)
	}
}

func TestLastStoneWins(t *testing.T) {
	g := New([]string{"a", "b"})
	players := []string{"a", "b"}
	for i := 0; i < StartPile/MaxTake; i++ {
		if over, _, _ := g.Result(); over {
			t.Fatal("game ended early")
		}
		if err := g.Apply(players[i%2], &pb.GameAction{ActionType: ActionTake, Data: []byte{MaxTake}}); err != nil {
			t.Fatal(err)
		}
	}
	over, winner, reason := g.Result()
	if !over || winner != "a" || reason == "" {
		t.Fatalf("got over=%v winner=%q reason=%q", over, winner, reason)
	}
	var st State
	if err := json.Unmarshal(g.State(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Pile != 0 || st.LastBy != "a" || st.LastTake != MaxTake {
		t.Fatalf("unexpected state %+v", st)
	}
}

package game

// Expire runs the session's turn-timer callback for turn, as the timer's
// goroutine does when that turn runs out.
func (s *Session) Expire(turn int32) { s.onTimeout(turn) }

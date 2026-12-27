package service

import (
	"math"

	"github.com/newo-ether/filo/internal/protocol"
)

// A meter always belongs to one session, with both numbers from its native
// owner. Never substitute cumulative spend or guess context size from a name.
type nativeContext struct {
	Tokens *float64
	Window float64
}

func (c *nativeContext) apply(r *protocol.Runtime) {
	if c == nil || r == nil || c.Tokens == nil || !meterNumber(*c.Tokens) || c.Window <= 0 || !meterNumber(c.Window) {
		return
	}
	r.ContextTokens, r.ContextWindow = c.Tokens, &c.Window
}

func meterNumber(n float64) bool {
	return n >= 0 && n <= math.MaxInt32 && n == math.Trunc(n)
}

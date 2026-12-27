package service

import (
	"math"

	"github.com/newo-ether/filo/internal/protocol"
)

// A meter always belongs to one session, with each sample from its native
// owner. Never substitute cumulative spend or guess context size from a name.
type nativeContext struct {
	Tokens *float64
	Window float64
}

func (c *nativeContext) apply(r *protocol.Runtime) {
	if c == nil || r == nil || (c.Tokens != nil && !meterNumber(*c.Tokens)) || !meterNumber(c.Window) {
		return
	}
	// A stopped first request can yield just a limit. Older harnesses may
	// publish usage alone. Never turn either missing field into a zero.
	if c.Tokens != nil {
		r.ContextTokens = c.Tokens
	}
	if c.Window > 0 {
		r.ContextWindow = &c.Window
	}
}

func meterNumber(n float64) bool {
	return n >= 0 && n <= math.MaxInt32 && n == math.Trunc(n)
}

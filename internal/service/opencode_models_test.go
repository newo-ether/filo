package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type catalogRefresh struct {
	sessionAPI
	n    int
	fail bool
}

func (c *catalogRefresh) request(_ context.Context, path string, input, out any) error {
	c.n++
	if path != "model" || input != nil || c.fail {
		return sourceAccessChanged()
	}
	if c.n == 1 {
		return json.Unmarshal([]byte(`{"data":[]}`), out)
	}
	return json.Unmarshal([]byte(`{"data":[{"id":"flash","providerID":"p","enabled":true}]}`), out)
}
func TestOpenCodeRefreshesOnlyAnEmptyModelRead(t *testing.T) {
	c := &catalogRefresh{}
	p := openCodeProvider{c}
	m, err := p.Models(context.Background())
	if err != nil || len(m) != 1 || m[0].ID != "p/flash" || c.n != 2 {
		t.Fatalf("model refresh %v %v", m, err)
	}
	c.n = 0
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := p.Models(ctx); !errors.Is(err, context.Canceled) || c.n > 1 {
		t.Fatal("retried after cancellation")
	}
	c.n, c.fail = 0, true
	if _, err := p.Models(context.Background()); err == nil || c.n != 1 {
		t.Fatal("retried after access changed")
	}
}

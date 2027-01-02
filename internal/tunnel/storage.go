package tunnel

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func read(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 1024 || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, ErrUnavailable
	}
	return os.ReadFile(path)
}

// Address is for an explicit pairing request through the private management path only.
func Address(dir string) (string, error) {
	data, err := read(filepath.Join(dir, "tailcat.json"))
	var id identity
	if err != nil || json.Unmarshal(data, &id) != nil || id.Node.IsZero() || id.PSK.IsZero() || id.Region <= 0 {
		return "", ErrUnavailable
	}
	return id.address(), nil
}

func open(ctx context.Context, dir string, port int) (net.Listener, error) {
	path := filepath.Join(dir, "tailcat.json")
	data, err := read(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, ErrUnavailable
	}
	l, state, _, err := Listen(ctx, data, port)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		f, e := os.CreateTemp(dir, ".identity-*")
		if e == nil {
			defer os.Remove(f.Name())
			if e = protect(f.Name()); e == nil {
				_, e = f.Write(state)
			}
			if f.Close() != nil {
				e = ErrUnavailable
			}
			if e == nil {
				e = os.Link(f.Name(), path)
			}
		}
		if e != nil {
			l.Close()
			return nil, ErrUnavailable
		}
	}
	return l, nil
}

// Serve retries only listener setup, never an application request. Losing
// bootstrap connectivity must not take down the original listener.
func Serve(ctx context.Context, dir string, port int, serve func(net.Listener) error) {
	for ctx.Err() == nil {
		if l, err := open(ctx, dir, port); err == nil {
			stop := context.AfterFunc(ctx, func() { l.Close() })
			_ = serve(l)
			if stop() {
				l.Close()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

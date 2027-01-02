package service

import (
	"context"
	"errors"
	"github.com/newo-ether/filo/internal/tunnel"
	"net/http"
)

func gatewayTransport(config map[string]any, bind string) (string, bool, error) {
	switch config["transport"] {
	case nil, "", "ip":
		return bind, false, nil
	case "both":
		return bind, true, nil
	case "tailcat":
		return "127.0.0.1", true, nil
	default:
		return "", false, errors.New("invalid gateway transport")
	}
}

func serveTailcat(dir string, server *http.Server) func() {
	ctx, cancel := context.WithCancel(context.Background())
	go tunnel.Serve(ctx, dir, 7435, server.Serve)
	return cancel
}

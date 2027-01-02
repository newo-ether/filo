// Package tunnel owns a single service's private, persistent Tailcat identity.
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"time"

	tc "github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
)

type identity struct {
	Address string
	Node    key.NodePrivate
	PSK     tc.PresharedKey
	Region  tailcfg.DERPRegionID
}

var ErrUnavailable = errors.New("Tailcat unavailable")

func Listen(parent context.Context, state []byte, port int) (net.Listener, []byte, string, error) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	var id identity
	if len(state) == 0 {
		info := tc.ConnInfo{RegionID: -1}
		if info.Expand(ctx, tc.ExpandForServer) != nil || len(info.Region) != 1 {
			return nil, nil, "", ErrUnavailable
		}
		id = identity{Node: key.NewNode(), PSK: tc.NewPresharedKey(), Region: info.Region[0].RegionID}
	} else if json.Unmarshal(state, &id) != nil || id.Node.IsZero() || id.PSK.IsZero() || id.Region <= 0 {
		return nil, nil, "", ErrUnavailable
	}
	s := &tc.Server{Key: id.Node, PresharedKey: id.PSK, RegionID: id.Region, Logf: logger.Discard}
	l, err := s.Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		s.Close()
		return nil, nil, "", ErrUnavailable
	}
	encoded, _ := json.Marshal(withAddress(id))
	return &listener{l, s}, encoded, id.address(), nil
}

func (id identity) address() string {
	pub := id.Node.Public()
	info := tc.ConnInfo{ServerPublic: tc.NodePublic{NodePublic: pub}, ServerDiscoPublic: tc.DiscoPublicForNode(id.Node), PresharedKey: id.PSK, RegionID: id.Region}
	return string(info.Addr())
}

type listener struct {
	net.Listener
	server *tc.Server
}

func (l *listener) Close() error {
	l.Listener.Close()
	return l.server.Close()
}

func withAddress(id identity) identity { id.Address = id.address(); return id }

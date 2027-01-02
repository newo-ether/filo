package service

import (
	"github.com/newo-ether/conch/encryptedhttp"
	"net/http"
)

type PublicServer struct {
	*Server
	channel http.Handler
}

func (s *PublicServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bounded := newDeadlineResponseWriter(w, responseWriteTimeout)
	defer bounded.finish()
	s.channel.ServeHTTP(bounded, r)
}

// NewPublicServer is the only supported public network entry point. Private
// loopback executor links retain their separate authentication and lifecycle.
func NewPublicServer(options ServerOptions) (*PublicServer, error) {
	application, err := NewServer(options)
	if err != nil {
		return nil, err
	}
	return encryptedGateway(application, options.Token)
}

func encryptedGateway(application *Server, token string) (*PublicServer, error) {
	channel, err := encryptedhttp.New([]byte(token), application)
	if err != nil {
		return nil, err
	}
	return &PublicServer{Server: application, channel: channel}, nil
}

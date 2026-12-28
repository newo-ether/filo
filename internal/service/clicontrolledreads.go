package service

import (
	"context"

	"github.com/newo-ether/filo/internal/codexcli"
	"github.com/newo-ether/filo/internal/protocol"
)

// cliControlledMetadata never allocates a native writer for metadata reads.
// Per-task settings use the admitted executor's own native model catalog.
type cliControlledMetadata struct {
	reader   *codexcli.Adapter
	metadata CLIReadMetadata
}

func (m cliControlledMetadata) Models() ([]protocol.Model, error) {
	if m.metadata != nil {
		return m.metadata.Models(context.Background())
	}
	return m.reader.Models(context.Background())
}
func (cliControlledMetadata) Rename(string, string) (protocol.Session, error) {
	return protocol.Session{}, codexcli.ErrUnsupported
}
func (cliControlledMetadata) Archive(string) (string, error) { return "", codexcli.ErrUnsupported }
func (cliControlledMetadata) PrepareShutdown() error         { return nil }

func (s *CLIControlledSessions) Models(ctx context.Context) ([]protocol.Model, error) {
	if s.metadata != nil {
		return s.metadata.Models(ctx)
	}
	return s.reader.Models(ctx)
}

func (s *CLIControlledSessions) Usage(ctx context.Context) (protocol.AccountUsage, error) {
	if s.metadata != nil {
		return s.metadata.Usage(ctx)
	}
	return s.reader.Usage(ctx)
}

func (s *CLIControlledSessions) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	return s.liveCatalog(ctx, cursor)
}

func (s *CLIControlledSessions) Read(ctx context.Context, id, cursor string, activity bool, excluded []string) (protocol.ConversationPage, error) {
	ctx, err := s.fenced(ctx)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	// Observation is admitted only by a catalog scan. Never substitute a
	// writer for a failed daemon call or resume the native thread.
	if s.writers.admitted(id) && !s.isShared(id) {
		return s.readWriter(ctx, id, cursor, activity, excluded)
	}
	// A known ID is not an admission. Only an existing live connection may
	// supply the current page and the historical turns behind it.
	target, entry, err := s.liveEntry(ctx, id)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	inner, err := target.Access(ctx, id)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	if !inner.Capabilities.Live {
		return protocol.ConversationPage{}, protocol.ErrSessionGone
	}
	page, err := target.Read(protocol.WithAccessBinding(ctx, inner.Binding), id, cursor, activity, excluded)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	access, err := s.Access(ctx, id)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	if !target.sameEntry(id, entry) || (target == s.shared) != s.isShared(id) {
		return protocol.ConversationPage{}, taskAccessChanged()
	}
	page.Access = &access
	return page, nil
}

func (s *CLIControlledSessions) Attach(ctx context.Context, id string) (func(), error) {
	if _, err := s.Read(ctx, id, "", false, nil); err != nil {
		return nil, err
	}
	return func() {}, nil
}

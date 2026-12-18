package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// Desktop restart launches the replacement before asking the old window to
// quit. Serialize resume --last across desktops for this workspace only.
// Allow the desktop's 15-second stalled-quit watchdog time to run.
func (s *Service) startCodexPTY(params StartParams) (PTY, error) {
	ctx, cancel := context.WithTimeout(s.d.Context(), 20*time.Second)
	defer cancel()
	owner := flock.New(filepath.Join(params.Dir, ".erun-codex.lock"))
	ok, err := owner.TryLockContext(ctx, 100*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) || (!ok && err == nil) {
		return nil, fmt.Errorf("cannot resume Codex in %s: close the previous ERun session and retry", params.Dir)
	}
	if err != nil {
		return nil, fmt.Errorf("lock Codex workspace %s: %w", params.Dir, err)
	}
	pty, err := s.d.StartTerminal(params)
	if err != nil {
		_ = owner.Close()
		return nil, err
	}
	return &codexPTY{PTY: pty, owner: owner}, nil
}

// Wait handles natural exits and Close handles deliberate shutdown. Flock
// serializes concurrent unlocks and leaves the inode in place for waiters.
type codexPTY struct {
	PTY
	owner *flock.Flock
}

func (p *codexPTY) Wait() error {
	return errors.Join(p.PTY.Wait(), p.owner.Close())
}

func (p *codexPTY) Close() error {
	return errors.Join(p.PTY.Close(), p.owner.Close())
}

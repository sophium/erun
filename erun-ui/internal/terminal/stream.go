package terminal

import (
	"context"
	"io"
	"sync"
)

// A pod owns its PTY. The host forwards bytes and resize events without
// launching a second terminal or putting the desktop's stdin into raw mode.
type streamPTY struct {
	*io.PipeReader
	input  *io.PipeWriter
	cancel context.CancelFunc
	sizes  chan [2]uint16
	done   chan struct{}
	err    error
	resize sync.Mutex
}

type streamInput struct {
	*io.PipeReader
	ctx   context.Context
	sizes <-chan [2]uint16
}

func (s streamInput) NextSize() (uint16, uint16, bool) {
	select {
	case <-s.ctx.Done():
		return 0, 0, false
	case v := <-s.sizes:
		return v[0], v[1], true
	}
}

func StartStream(parent context.Context, params StartParams, run func(context.Context, io.Reader, io.Writer) error) PTY {
	ctx, cancel := context.WithCancel(parent)
	in, writer := io.Pipe()
	reader, out := io.Pipe()
	s := &streamPTY{PipeReader: reader, input: writer, cancel: cancel, sizes: make(chan [2]uint16, 1), done: make(chan struct{})}
	_ = s.Resize(params.Cols, params.Rows)
	stop := context.AfterFunc(ctx, func() { _ = in.Close(); _ = out.Close() })
	go func() {
		defer close(s.done)
		defer cancel()
		defer stop()
		defer func() { _ = in.Close(); _ = out.Close() }()
		s.err = run(ctx, streamInput{in, ctx, s.sizes}, out)
	}()
	return s
}

func (s *streamPTY) Write(data []byte) (int, error) { return s.input.Write(data) }
func (s *streamPTY) Close() error                   { s.cancel(); _ = s.input.Close(); return s.PipeReader.Close() }
func (s *streamPTY) Wait() error                    { <-s.done; return s.err }
func (s *streamPTY) Pid() int                       { return 0 }
func (s *streamPTY) Alive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (s *streamPTY) Resize(cols, rows int) error {
	cols, rows = ClampSize(cols, rows)
	s.resize.Lock()
	defer s.resize.Unlock()
	select {
	case <-s.sizes:
	default:
	}
	s.sizes <- [2]uint16{uint16(cols), uint16(rows)}
	return nil
}

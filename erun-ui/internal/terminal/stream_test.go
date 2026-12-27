package terminal

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"
)

func TestStreamWithoutHostTerminal(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session := StartStream(ctx, StartParams{Cols: 80, Rows: 24}, echoStreamSize)
	defer func() { _ = session.Close() }()
	first := make([]byte, 5)
	if _, err := io.ReadFull(session, first); err != nil || string(first) != "80x24" {
		t.Fatalf("initial size %q: %v", first, err)
	}
	if err := session.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(session, "x"); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(session)
	if err != nil || string(data) != "x 120x40" {
		t.Fatalf("resized stream %q: %v", data, err)
	}
	if err = session.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestClosingStreamReleasesBlockedInput(t *testing.T) {
	s := StartStream(t.Context(), StartParams{}, func(_ context.Context, in io.Reader, _ io.Writer) error {
		_, err := io.Copy(io.Discard, in)
		return err
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream still waiting on input")
	}
}

func echoStreamSize(_ context.Context, in io.Reader, out io.Writer) error {
	sizes, ok := in.(streamInput)
	if !ok {
		return fmt.Errorf("missing resize channel")
	}
	w, h, _ := sizes.NextSize()
	if _, err := fmt.Fprintf(out, "%dx%d", w, h); err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(in, b[:]); err != nil {
		return err
	}
	w, h, _ = sizes.NextSize()
	_, err := fmt.Fprintf(out, "%s %dx%d", b[:], w, h)
	return err
}

package terminal

import "testing"

func TestBracketedPasteModeFollowsTheProgramAcrossChunks(t *testing.T) {
	var mode bracketedPasteMode
	if got := mode.frame("hi"); got != "hi" {
		t.Fatalf("frame before the program asked = %q, want the text unchanged", got)
	}

	// The enabling sequence split across two reads, as a PTY may deliver it.
	mode.observe([]byte("prompt\x1b[?20"))
	mode.observe([]byte("04h> "))
	if got, want := mode.frame("hi"), "\x1b[200~hi\x1b[201~"; got != want {
		t.Fatalf("frame after a split enable = %q, want %q", got, want)
	}

	mode.observe([]byte("bye\x1b[?2004l"))
	if got := mode.frame("hi"); got != "hi" {
		t.Fatalf("frame after the program disabled it = %q, want the text unchanged", got)
	}

	// Both in one chunk: the later one wins.
	mode.observe([]byte("\x1b[?2004l...\x1b[?2004h"))
	if !mode.enabled {
		t.Fatal("expected the later enable to win over an earlier disable in the same chunk")
	}
	mode.observe([]byte("plain output with no mode change"))
	if !mode.enabled {
		t.Fatal("output without a mode sequence must not change the mode")
	}
}

func TestFrameAsPasteLeavesEmptyTextAlone(t *testing.T) {
	session := &Session{}
	session.bracketedPaste.observe([]byte("\x1b[?2004h"))
	if got := session.FrameAsPaste(""); got != "" {
		t.Fatalf("FrameAsPaste(\"\") = %q, want empty", got)
	}
}

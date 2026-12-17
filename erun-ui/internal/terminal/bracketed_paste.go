package terminal

import "bytes"

var (
	bracketedPasteEnable  = []byte("\x1b[?2004h")
	bracketedPasteDisable = []byte("\x1b[?2004l")
)

const (
	bracketedPasteStart = "\x1b[200~"
	bracketedPasteEnd   = "\x1b[201~"
)

// bracketedPasteMode follows whether the session's program has asked for
// bracketed paste (DECSET 2004). Text the desktop types for a program must reach
// it as one paste when it can: a program that reads a burst of keystrokes as a
// paste — Codex does, whenever its event loop falls behind its input — takes the
// Enter that follows as a newline, so the text is never submitted.
type bracketedPasteMode struct {
	enabled bool
	// tail carries the end of the previous chunk, so a sequence split across two
	// reads is still seen.
	tail []byte
}

func (m *bracketedPasteMode) observe(chunk []byte) {
	data := make([]byte, 0, len(m.tail)+len(chunk))
	data = append(data, m.tail...)
	data = append(data, chunk...)
	enable := bytes.LastIndex(data, bracketedPasteEnable)
	disable := bytes.LastIndex(data, bracketedPasteDisable)
	switch {
	case enable > disable:
		m.enabled = true
	case disable > enable:
		m.enabled = false
	}
	keep := len(bracketedPasteEnable) - 1
	if len(data) > keep {
		data = data[len(data)-keep:]
	}
	m.tail = append(m.tail[:0], data...)
}

func (m *bracketedPasteMode) frame(text string) string {
	if !m.enabled || text == "" {
		return text
	}
	return bracketedPasteStart + text + bracketedPasteEnd
}

// FrameAsPaste returns text framed as one bracketed paste when the session's
// program has enabled bracketed paste, and unchanged otherwise. Call it under the
// terminal lock.
func (s *Session) FrameAsPaste(text string) string {
	return s.bracketedPaste.frame(text)
}

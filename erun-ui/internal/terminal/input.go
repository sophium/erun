package terminal

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	goruntime "runtime"
	"strings"
	"time"

	configpkg "github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

func (s *Service) SendSessionInput(sessionID int, data string) error {
	if data == "" {
		return nil
	}

	s.mu.Lock()
	managed := s.sessionBySerialLocked(sessionID)
	s.mu.Unlock()
	if managed == nil || managed.PTY == nil {
		return nil
	}

	if _, err := io.WriteString(managed.PTY, data); err != nil {
		return err
	}
	s.noteSessionInput(managed)
	s.clearAwaitingPostRespawnInput(managed)
	s.RecordActivity(managed.Selection)
	if id, ok := OrchestratorIDFromKey(managed.Key); ok {
		// Real input rearms the orchestrator pacing nudge.
		s.d.RearmOrchestratorPacing(id)
	}
	return nil
}

func (s *Service) clearAwaitingPostRespawnInput(managed *Session) {
	if managed == nil {
		return
	}
	s.mu.Lock()
	managed.awaitingPostRespawnInput = false
	s.mu.Unlock()
}

func (s *Service) isAwaitingPostRespawnInput(managed *Session) bool {
	if managed == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return managed.awaitingPostRespawnInput
}

func (s *Service) RecordActivity(selection uimodel.Selection) {
	selection = uimodel.NormalizeSelection(selection)
	if selection.Tenant == "" || selection.Environment == "" {
		return
	}
	_ = s.d.RecordEnvironmentActivity(model.EnvironmentActivityParams{
		Tenant:      selection.Tenant,
		Environment: selection.Environment,
		Kind:        configpkg.ActivityKindCLI,
	})
}

// SavePastedFile copies a pasted file of any type into the runtime pod and
// returns its in-pod path.
func (s *Service) SavePastedFile(sessionID int, payload PastedFilePayload) (PastedFileResult, error) {
	data, mimeType, err := decodePastedFilePayload(payload)
	if err != nil {
		return PastedFileResult{}, err
	}
	return s.savePastedBytes(sessionID, data, mimeType, payload.Name)
}

// SaveDroppedFile copies a file dropped onto the window, named by its host
// path, into the runtime pod the same way a pasted file is copied.
func (s *Service) SaveDroppedFile(sessionID int, hostPath string) (PastedFileResult, error) {
	data, name, err := readDroppedFile(hostPath)
	if err != nil {
		return PastedFileResult{}, err
	}
	return s.savePastedBytes(sessionID, data, droppedFileMIMEType(name, data), name)
}

func (s *Service) savePastedBytes(sessionID int, data []byte, mimeType, name string) (PastedFileResult, error) {
	s.mu.Lock()
	managed := s.sessionBySerialLocked(sessionID)
	s.mu.Unlock()
	if managed == nil || managed.PTY == nil {
		return PastedFileResult{}, fmt.Errorf("no active terminal session")
	}

	params := PasteParams{Data: data, MIMEType: mimeType, Name: name}
	if runsOnHost(managed.Kind) {
		return savedPastedFile(s.d.SaveHostPastedFile(params))
	}

	result, err := resolve.ResolveOpen(s.d.Store, model.OpenParams{
		Tenant:      managed.Selection.Tenant,
		Environment: managed.Selection.Environment,
	})
	if err != nil {
		return PastedFileResult{}, err
	}
	if result.EnvConfig.Type == configpkg.EnvironmentTypeHost {
		// A host environment's shell is a process on this machine; it has no pod.
		return savedPastedFile(s.d.SaveHostPastedFile(params))
	}
	params.Result = result
	return savedPastedFile(s.d.SavePastedFile(params))
}

// runsOnHost reports whether a session of kind runs its program on this machine
// (an orchestrator, the Local shell, a Contribute tab), so it has no pod to copy a
// paste into.
func runsOnHost(kind Kind) bool {
	switch kind {
	case KindOrchestrator, KindLocal, KindCommand, KindContributeERun, KindContributeAI:
		return true
	case KindOpen, KindAI:
		return false
	default:
		return false
	}
}

func savedPastedFile(path string, err error) (PastedFileResult, error) {
	if err != nil {
		return PastedFileResult{}, err
	}
	return PastedFileResult{Path: path}, nil
}

func (s *Service) ResizeSession(sessionID, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}

	s.mu.Lock()
	managed := s.sessionBySerialLocked(sessionID)
	if managed != nil {
		managed.LastCols = cols
		managed.LastRows = rows
	}
	s.mu.Unlock()
	if managed == nil || managed.PTY == nil {
		return nil
	}

	return managed.PTY.Resize(cols, rows)
}

// RepaintSession forces a full repaint with a shrink-and-restore WINCH, since
// main-screen TUIs repaint only on a geometry change. Unlike
// maybeNudgeAIRepaint it ignores repaintNudged: every switch wants a repaint.
func (s *Service) RepaintSession(sessionID int) error {
	s.mu.Lock()
	managed := s.sessionBySerialLocked(sessionID)
	var cols, rows int
	var gen uint64
	var typedRecently bool
	if managed != nil {
		cols, rows = managed.LastCols, managed.LastRows
		gen = managed.inputGen
		typedRecently = typedRecentlyLocked(managed)
	}
	s.mu.Unlock()
	if managed == nil || managed.PTY == nil {
		return nil
	}
	if typedRecently {
		// Resizing under a line being typed corrupts it.
		return nil
	}
	// Shells and alt-screen apps rebuild from the replayed buffer.
	if !needsWINCHRepaint(managed) {
		return nil
	}
	// No attach delay: the program is already attached.
	go s.nudgeAIRepaint(managed, cols, rows, 0, gen)
	return nil
}

func decodePastedFilePayload(payload PastedFilePayload) ([]byte, string, error) {
	value := strings.TrimSpace(payload.Data)
	mimeType := strings.TrimSpace(payload.MIMEType)
	if strings.HasPrefix(value, "data:") {
		header, body, ok := strings.Cut(value, ",")
		if !ok {
			return nil, "", fmt.Errorf("pasted file data URL is malformed")
		}
		value = body
		if mimeType == "" {
			mediaType := strings.TrimPrefix(header, "data:")
			mediaType, _, _ = strings.Cut(mediaType, ";")
			mimeType = strings.TrimSpace(mediaType)
		}
	}
	if value == "" {
		return nil, "", fmt.Errorf("pasted file data is empty")
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, "", fmt.Errorf("decode pasted file: %w", err)
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("pasted file data is empty")
	}
	return data, mimeType, nil
}

// aiRepaintNudgeDelay lets `dtach -A` reattach first; aiRepaintNudgeSettle keeps
// the two SIGWINCHes from coalescing.
var (
	aiRepaintNudgeDelay  = 400 * time.Millisecond
	aiRepaintNudgeSettle = defaultAIRepaintNudgeSettle()
)

// aiRepaintInputQuiet is generous: a skipped repaint costs a keypress, a bad
// reflow costs the message.
const aiRepaintInputQuiet = 1500 * time.Millisecond

// noteSessionInput records that real user input just reached this pane.
func (s *Service) noteSessionInput(managed *Session) {
	if managed == nil {
		return
	}
	s.mu.Lock()
	managed.inputGen++
	managed.LastInputAt = time.Now()
	s.mu.Unlock()
}

// sessionInputGen reads the pane's input counter so a nudge can detect input
// that arrived after it was scheduled.
func (s *Service) sessionInputGen(managed *Session) uint64 {
	if managed == nil {
		return 0
	}
	s.mu.Lock()
	gen := managed.inputGen
	s.mu.Unlock()
	return gen
}

// typedRecentlyLocked: caller holds s.mu.
func typedRecentlyLocked(managed *Session) bool {
	return !managed.LastInputAt.IsZero() && time.Since(managed.LastInputAt) < aiRepaintInputQuiet
}

// defaultAIRepaintNudgeSettle is longer on Windows, where kubectl exec polls the
// terminal size (~250ms) instead of receiving SIGWINCH.
func defaultAIRepaintNudgeSettle() time.Duration {
	if goruntime.GOOS == "windows" {
		return 600 * time.Millisecond
	}
	return 150 * time.Millisecond
}

// aiAttachMarker is the OSC 0 title the bootstrap prints right before `dtach -A`
// reattaches; the first output overall would be too early.
var aiAttachMarker = []byte("\x1b]0;")

func isAITabKind(managed *Session) bool {
	return managed != nil &&
		(managed.Kind == KindAI || managed.Kind == KindContributeAI)
}

// needsWINCHRepaint covers AI tabs and orchestrators. It is separate from
// isAITabKind, whose activity accounting excludes orchestrators.
func needsWINCHRepaint(managed *Session) bool {
	return isAITabKind(managed) || (managed != nil && managed.Kind == KindOrchestrator)
}

// maybeNudgeAIRepaint nudges once when the attach marker first appears.
func (s *Service) maybeNudgeAIRepaint(managed *Session, chunk []byte) {
	if !needsWINCHRepaint(managed) || !bytes.Contains(chunk, aiAttachMarker) {
		return
	}
	s.mu.Lock()
	if managed.repaintNudged || managed.Closed {
		s.mu.Unlock()
		return
	}
	if typedRecentlyLocked(managed) {
		// Typing will redraw anyway. repaintNudged stays unset so a later chunk can
		// still nudge.
		s.mu.Unlock()
		return
	}
	managed.repaintNudged = true
	cols, rows := managed.LastCols, managed.LastRows
	gen := managed.inputGen
	s.mu.Unlock()
	go s.nudgeAIRepaint(managed, cols, rows, aiRepaintNudgeDelay, gen)
}

// nudgeAIRepaint shrinks the backend pty by one row and restores it; the local
// xterm is never resized.
func (s *Service) nudgeAIRepaint(managed *Session, cols, rows int, initialDelay time.Duration, gen uint64) {
	if cols <= 0 || rows <= 1 {
		return
	}
	if initialDelay > 0 {
		time.Sleep(initialDelay)
	}
	// Nothing is resized yet, so bailing on input costs nothing.
	if s.sessionInputGen(managed) != gen {
		return
	}
	if !s.resizeSessionIfLive(managed, cols, rows-1) {
		return
	}
	// The pty is now a row short and must be restored on every path.
	s.awaitRepaintSettle(managed, gen)
	s.resizeSessionIfLive(managed, cols, rows)
}

// awaitRepaintSettle returns early on input.
func (s *Service) awaitRepaintSettle(managed *Session, gen uint64) {
	const slice = 10 * time.Millisecond
	for waited := time.Duration(0); waited < aiRepaintNudgeSettle; waited += slice {
		time.Sleep(slice)
		if s.sessionInputGen(managed) != gen {
			return
		}
	}
}

// resizeSessionIfLive tolerates a session exiting mid-nudge.
func (s *Service) resizeSessionIfLive(managed *Session, cols, rows int) bool {
	s.mu.Lock()
	session := managed.PTY
	closed := managed.Closed
	s.mu.Unlock()
	if session == nil || closed {
		return false
	}
	_ = session.Resize(cols, rows)
	return true
}

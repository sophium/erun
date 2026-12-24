package workspace

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

// Extract into a fresh staging directory. Never follow an archive entry out
// of that directory, including via a previously extracted symlink.
func unpackWorkspaceArchive(input io.Reader, destination string) error {
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	reader := tar.NewReader(input)
	for {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			// GNU tar pads to a block boundary. Drain the pipe before waiting for ssh.
			_, err = io.Copy(io.Discard, input)
			return err
		}
		if err != nil {
			return err
		}
		err = extractWorkspaceEntry(root, h, reader)
		if err != nil {
			return err
		}
	}
}

func extractWorkspaceEntry(root *os.Root, h *tar.Header, reader io.Reader) error {
	name, err := filepath.Localize(path.Clean(h.Name))
	if err != nil || !SafeWorkspaceSyncPath(name) {
		return fmt.Errorf("invalid archive path %q", h.Name)
	}
	if err = root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	switch h.Typeflag {
	case tar.TypeDir:
		err = root.MkdirAll(name, 0o755)
	case tar.TypeReg:
		return writeWorkspaceFile(root, h, reader, name)
	case tar.TypeSymlink:
		err = root.Symlink(h.Linkname, name)
	case tar.TypeLink:
		return linkWorkspaceEntry(root, h, name)

	default:
		return fmt.Errorf("unsupported workspace file type %d", h.Typeflag)
	}
	return err
}

func writeWorkspaceFile(root *os.Root, h *tar.Header, reader io.Reader, name string) error {
	var err error
	f, openErr := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if openErr != nil {
		return openErr
	}
	_, err = io.Copy(f, reader)
	if err == nil {
		err = f.Chmod(h.FileInfo().Mode().Perm())
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && !h.ModTime.IsZero() {
		err = root.Chtimes(name, h.ModTime, h.ModTime)
	}
	return err
}

func linkWorkspaceEntry(root *os.Root, h *tar.Header, name string) error {
	target, linkErr := filepath.Localize(path.Clean(h.Linkname))
	if linkErr != nil || !SafeWorkspaceSyncPath(target) {
		return fmt.Errorf("invalid archive link %q", h.Linkname)
	}
	return root.Link(target, name)
}

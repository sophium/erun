package workspace

import (
	"archive/tar"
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
	defer root.Close()
	reader := tar.NewReader(input)
	for {
		h, err := reader.Next()
		if err == io.EOF {
			// GNU tar pads to a block boundary. Drain the pipe before waiting for ssh.
			_, err = io.Copy(io.Discard, input)
			return err
		}
		if err != nil {
			return err
		}
		name, err := filepath.Localize(path.Clean(h.Name))
		if err != nil || !SafeWorkspaceSyncPath(name) {
			return fmt.Errorf("invalid archive path %q", h.Name)
		}
		if err = root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0755)
		case tar.TypeReg:
			f, openErr := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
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
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		case tar.TypeLink:
			target, linkErr := filepath.Localize(path.Clean(h.Linkname))
			if linkErr != nil || !SafeWorkspaceSyncPath(target) {
				return fmt.Errorf("invalid archive link %q", h.Linkname)
			}
			err = root.Link(target, name)
		default:
			return fmt.Errorf("unsupported workspace file type %d", h.Typeflag)
		}
		if err != nil {
			return err
		}
	}
}

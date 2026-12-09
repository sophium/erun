package terminal

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// readDroppedFile reads a path the native drop handed over. Only an absolute
// path to a non-empty regular file is accepted: a dropped folder has no
// single file to copy.
func readDroppedFile(hostPath string) ([]byte, string, error) {
	hostPath = strings.TrimSpace(hostPath)
	if hostPath == "" || !filepath.IsAbs(hostPath) {
		return nil, "", fmt.Errorf("dropped file path %q is not absolute", hostPath)
	}
	info, err := os.Stat(hostPath)
	if err != nil {
		return nil, "", fmt.Errorf("read dropped file: %w", err)
	}
	name := filepath.Base(hostPath)
	if info.IsDir() {
		return nil, "", fmt.Errorf("%s is a folder; drop the files inside it instead", name)
	}
	if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%s is not a regular file", name)
	}
	data, err := os.ReadFile(hostPath)
	if err != nil {
		return nil, "", fmt.Errorf("read dropped file: %w", err)
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("dropped file %s is empty", name)
	}
	return data, name, nil
}

// droppedFileMIMEType prefers the extension, as a browser's File.type does,
// and sniffs the content only when the extension is unknown.
func droppedFileMIMEType(name string, data []byte) string {
	if byExtension := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExtension != "" {
		mediaType, _, _ := strings.Cut(byExtension, ";")
		return strings.TrimSpace(mediaType)
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(data), ";")
	return strings.TrimSpace(mediaType)
}

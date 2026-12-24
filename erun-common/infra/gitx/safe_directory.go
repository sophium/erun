package gitx

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/sophium/erun/erun-common/base/core"
)

// EnsureSafeDirectory implements the pod's git config --global --add for
// ordinary files. Append only the new section so comments and existing
// ordering are preserved. Git owns symlinks and unusual config locations.
func EnsureSafeDirectory(ctx core.Context, dir string) (bool, error) {
	if runtime.GOOS == "windows" || core.HasBinaryOverride("git") || !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\x00\r\n\t") {
		return false, nil
	}
	path := globalWritePath()
	if !filepath.IsAbs(path) {
		return false, nil
	}
	return addSafeDirectory(ctx, path, dir)
}

func addSafeDirectory(ctx core.Context, path, dir string) (bool, error) {
	info, data, exists, ok := readSafeConfig(path, dir)
	if !ok || exists {
		return exists, nil
	}
	ctx.TraceCommand("", "git", "config", "--global", "--add", "safe.directory", dir)
	lock := path + ".lock"
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return true, err
	}
	defer func() {
		if f != nil {
			_ = f.Close()
			_ = os.Remove(lock)
		}
	}()
	// A completed writer between the initial read and our lock acquisition
	// must never be overwritten with a stale snapshot.
	if valid, err := validateConfigLock(f, path, info); !valid || err != nil {
		return err != nil, err
	}
	data = appendSafeDirectory(data, dir)
	if _, err = f.Write(data); err != nil {
		return true, err
	}
	if err = f.Close(); err != nil {
		return true, err
	}
	if err = os.Rename(lock, path); err != nil {
		return true, err
	}
	f = nil
	return true, nil
}

func globalWritePath() string {
	path, explicit := os.LookupEnv("GIT_CONFIG_GLOBAL")
	if explicit {
		return path
	}
	{
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		path = filepath.Join(home, ".gitconfig")
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			xdg := os.Getenv("XDG_CONFIG_HOME")
			if xdg == "" {
				xdg = filepath.Join(home, ".config")
			}
			alt := filepath.Join(xdg, "git", "config")
			if _, e := os.Lstat(alt); e == nil {
				path = alt
			} else if !os.IsNotExist(e) {
				return ""
			}
		}
	}
	return path
}

func readSafeConfig(path, dir string) (os.FileInfo, []byte, bool, bool) {
	info, err := os.Lstat(path)
	if !readableGlobalConfig(info, err) {
		return nil, nil, false, false
	}
	var data []byte
	if info != nil {
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, nil, false, false
		}
		cfg, err := gitconfig.ReadConfig(bytes.NewReader(data))
		if err != nil || bytes.HasSuffix(bytes.TrimRight(data, "\r\n"), []byte("\\")) {
			return nil, nil, false, false
		}
		if slices.Contains(cfg.Raw.Section("safe").OptionAll("directory"), dir) {
			return info, data, true, true
		}
	}
	return info, data, false, true
}

func validateConfigLock(f *os.File, path string, info os.FileInfo) (bool, error) {
	latest, err := os.Lstat(path)
	if info == nil {
		return os.IsNotExist(err), nil
	}
	if err != nil {
		return true, err
	}
	if !os.SameFile(info, latest) || latest.Size() != info.Size() || !latest.ModTime().Equal(info.ModTime()) {
		return false, nil
	}
	if err = f.Chmod(info.Mode().Perm()); err != nil {
		return true, err
	}
	return true, nil
}

func appendSafeDirectory(data []byte, dir string) []byte {
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(dir)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, "[safe]\n\tdirectory = \""+escaped+"\"\n"...)
	return data
}

func readableGlobalConfig(info os.FileInfo, err error) bool {
	return os.IsNotExist(err) || err == nil && info.Mode().IsRegular() && info.Size() <= 1<<20
}

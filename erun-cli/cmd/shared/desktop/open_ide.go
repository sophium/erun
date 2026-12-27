package desktop

import (
	"os"
	"path/filepath"

	"github.com/sophium/erun/erun-common/base/jetbrainsconfig"

	"github.com/sophium/erun/erun-common/base/model"
)

var (
	IdeUserHomeDir = os.UserHomeDir
	IdeGlob        = filepath.Glob
	IdeStat        = os.Stat
)

func ResolveIntelliJOptionsDir(hostOS model.HostOS) (string, error) {
	return jetbrainsconfig.ResolveOptionsDir(hostOS, IdeUserHomeDir, IdeGlob, IdeStat)
}

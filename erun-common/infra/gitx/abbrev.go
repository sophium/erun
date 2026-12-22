package gitx

import (
	"math/bits"
	"os"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// LocalShortCommit matches rev-parse --short, including collisions with
// non-commit objects. Alternate stores can introduce unseen collisions.
func LocalShortCommit(dir, rev string) (string, bool) {
	setting, ok := localOption(dir, "core", "abbrev")
	if !ok {
		return "", false
	}
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false
	}
	s, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return "", false
	}
	if _, err := s.Filesystem().Stat("objects/info/alternates"); !os.IsNotExist(err) {
		return "", false
	}
	c := localCommit(repo, rev)
	if c == nil {
		return "", false
	}
	full := c.Hash.String()
	var n int
	switch strings.ToLower(setting) {
	case "no", "false", "off":
		return full, true
	case "", "auto":
		// Git estimates the minimum from packed object counts, ignoring loose
		// objects. Only the header of each pack is needed for that estimate.
		packs, err := s.ObjectPacks()
		if err != nil {
			return "", false
		}
		var total uint64
		for _, h := range packs {
			f, err := s.Filesystem().Open("objects/pack/pack-" + h.String() + ".pack")
			if err != nil {
				return "", false
			}
			_, count, err := packfile.NewScanner(f).Header()
			f.Close()
			if err != nil {
				return "", false
			}
			total += uint64(count)
		}
		n = max(7, (bits.Len64(total)+1)/2)
	default:
		var err error
		n, err = strconv.Atoi(setting)
		if err != nil || n < 4 || n > len(full) {
			return "", false
		}
	}
	matches, err := s.HashesWithPrefix(c.Hash[:n/2])
	if err != nil {
		return "", false
	}
	found := false
	for _, hash := range matches {
		if hash == c.Hash {
			found = true
			continue
		}
		other := hash.String()
		for n < len(full) && other[:n] == full[:n] {
			n++
		}
	}
	return full[:n], found
}

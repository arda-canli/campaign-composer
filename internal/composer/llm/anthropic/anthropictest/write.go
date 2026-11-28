package anthropictest

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	cassettePrefix = "cassette-turn-"
	cassetteSuffix = ".sse"
)

// WriteCassettes saves bodies as cassette-turn-1.sse, cassette-turn-2.sse, ...
// in dir and returns the paths. Only after every new file is written does it
// delete the cassette-turn-N.sse files numbered above len(bodies), which an
// earlier, longer recording left behind: a replay test would otherwise read a
// turn that no longer belongs to the conversation. A failed write returns
// before anything is deleted, so the old set stays whole. Files in dir that
// are not cassette turns are never touched.
func WriteCassettes(dir string, bodies [][]byte) ([]string, error) {
	paths := make([]string, len(bodies))
	for i, body := range bodies {
		paths[i] = filepath.Join(dir, fmt.Sprintf("%s%d%s", cassettePrefix, i+1, cassetteSuffix))
		if err := os.WriteFile(paths[i], body, 0o600); err != nil {
			return nil, fmt.Errorf("write cassette %d: %w", i+1, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list cassettes: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, cassettePrefix) || !strings.HasSuffix(name, cassetteSuffix) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, cassettePrefix), cassetteSuffix))
		if err != nil || n <= len(bodies) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return nil, fmt.Errorf("remove stale cassette %s: %w", name, err)
		}
	}
	return paths, nil
}

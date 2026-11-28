package anthropictest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

func TestWriteCassettes_ANewShorterRecordingRemovesTheStaleTurns(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"cassette-turn-1.sse", "cassette-turn-2.sse", "cassette-turn-3.sse"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("old "+n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Other fixtures in the directory are not cassettes and stay.
	if err := os.WriteFile(filepath.Join(dir, "refusal.sse"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	written, err := anthropictest.WriteCassettes(dir, [][]byte{[]byte("new 1"), []byte("new 2")})
	if err != nil {
		t.Fatalf("WriteCassettes: %v", err)
	}

	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "<" + err.Error() + ">"
		}
		return string(b)
	}
	if got := read("cassette-turn-1.sse"); got != "new 1" {
		t.Errorf("turn 1 = %q, want the new content", got)
	}
	if got := read("cassette-turn-2.sse"); got != "new 2" {
		t.Errorf("turn 2 = %q, want the new content", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "cassette-turn-3.sse")); !os.IsNotExist(err) {
		t.Errorf("turn 3 still there (err %v), want it removed", err)
	}
	if got := read("refusal.sse"); got != "keep" {
		t.Errorf("refusal.sse = %q, want it untouched", got)
	}
	if len(written) != 2 {
		t.Errorf("written = %v, want the two new paths", written)
	}
}

func TestWriteCassettes_AFailedWriteLeavesTheOldSetAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cassette-turn-3.sse"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A directory where turn 2 should go makes its write fail.
	if err := os.Mkdir(filepath.Join(dir, "cassette-turn-2.sse"), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := anthropictest.WriteCassettes(dir, [][]byte{[]byte("a"), []byte("b")}); err == nil {
		t.Fatal("want an error")
	}

	if b, err := os.ReadFile(filepath.Join(dir, "cassette-turn-3.sse")); err != nil || string(b) != "old" {
		t.Errorf("turn 3 = %q (err %v), want the old file kept after a failed write", b, err)
	}
}

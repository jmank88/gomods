package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMatchesSkip(t *testing.T) {
	tests := []struct {
		rel   RelativePath
		skips []string
		want  bool
	}{
		{rel: "a", skips: []string{"a"}, want: true},
		{rel: "a/c", skips: []string{"a"}, want: true},
		{rel: "api", skips: []string{"a"}, want: false},
		{rel: "ab", skips: []string{"a"}, want: false},
		{rel: "a/c", skips: []string{"a/c"}, want: true},
		{rel: "a/c/d", skips: []string{"a/c"}, want: true},
		{rel: "a/cd", skips: []string{"a/c"}, want: false},
		{rel: ".", skips: []string{"."}, want: true},
		{rel: "a", skips: []string{"."}, want: false},
		{rel: "b", skips: []string{"a", "b"}, want: true},
		{rel: "b", skips: nil, want: false},
	}
	for _, tc := range tests {
		got := matchesSkip(tc.rel, tc.skips)
		if got != tc.want {
			t.Errorf("matchesSkip(%q, %v) = %v, want %v", tc.rel, tc.skips, got, tc.want)
		}
	}
}

func TestSymlinkReplaceDoesNotDeadlock(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	modADir := filepath.Join(dir, "a")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(modADir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "go.mod"), []byte("module example.com/real\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(modADir, "sym")
	if err := os.Symlink(realDir, symDir); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	modAContent := "module example.com/a\n\ngo 1.26.0\n\nreplace example.com/real => ./sym\n"
	if err := os.WriteFile(filepath.Join(modADir, "go.mod"), []byte(modAContent), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	saveGlobals(t)
	parallelism = 2

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := newMods().run(ctx, nil); err != nil {
		t.Fatalf("run failed: %v", err)
	}
}

func TestParallelOneDAG(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b", "c"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "c", "go.mod"), []byte("module example.com/c\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "go.mod"), []byte("module example.com/b\n\ngo 1.26.0\n\nreplace example.com/c => ../c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "go.mod"), []byte("module example.com/a\n\ngo 1.26.0\n\nreplace (\n\texample.com/b => ../b\n\texample.com/c => ../c\n)\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	saveGlobals(t)
	parallelism = 1
	without = true

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := newMods().run(ctx, []string{"echo", "ok"}); err != nil {
		t.Fatalf("run with -p 1 failed: %v", err)
	}
}

func saveGlobals(t *testing.T) {
	t.Helper()
	origCmdSh := cmdSh
	origForce := force
	origGoCmd := goCmd
	origParallelism := parallelism
	origSkips := skips
	origUnordered := unordered
	origVerbose := verbose
	origWithout := without
	t.Cleanup(func() {
		cmdSh = origCmdSh
		force = origForce
		goCmd = origGoCmd
		parallelism = origParallelism
		skips = origSkips
		unordered = origUnordered
		verbose = origVerbose
		without = origWithout
	})
	cmdSh = false
	force = false
	goCmd = false
	skips = nil
	unordered = false
	verbose = false
	without = false
}

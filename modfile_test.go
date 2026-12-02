package main

import (
	"os"
	"path/filepath"
	"testing"

	mod "golang.org/x/mod/module"
)

func TestFixVersion(t *testing.T) {
	tests := []struct {
		name string
		path string
		vers string
		want string
	}{
		{
			name: "canonical v1",
			path: "example.com/foo",
			vers: "v1.2.3",
			want: "v1.2.3",
		},
		{
			name: "canonical v0",
			path: "example.com/foo",
			vers: "v0.1.0",
			want: "v0.1.0",
		},
		{
			name: "canonical v2 on v2 path",
			path: "example.com/foo/v2",
			vers: "v2.0.0",
			want: "v2.0.0",
		},
		{
			name: "canonical gopkg v3",
			path: "gopkg.in/yaml.v3",
			vers: "v3.0.1",
			want: "v3.0.1",
		},
		{
			name: "empty version on v1 path",
			path: "example.com/foo",
			vers: "",
			want: "v0.0.1",
		},
		{
			name: "commit hash on v1 path",
			path: "example.com/foo",
			vers: "de9af12e0161b51eb708539ec9d9c67087fc872e",
			want: "v0.0.1",
		},
		{
			name: "empty version on v2 path",
			path: "example.com/foo/v2",
			vers: "",
			want: "v2.0.2",
		},
		{
			name: "commit hash on v2 path",
			path: "example.com/foo/v2",
			vers: "de9af12e0161b51eb708539ec9d9c67087fc872e",
			want: "v2.0.2",
		},
		{
			name: "v2 version on non-v2 path",
			path: "example.com/foo",
			vers: "v2.0.0",
			want: "v0.0.1",
		},
		{
			name: "v2 with build metadata on non-v2 path",
			path: "example.com/foo",
			vers: "v2.0.0+build",
			want: "v0.0.1",
		},
		{
			name: "v1 version on v2 path",
			path: "example.com/foo/v2",
			vers: "v1.0.0",
			want: "v2.0.3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := fixVersion(tc.path, tc.vers)
			if err != nil {
				t.Fatalf("fixVersion(%q, %q) unexpected error: %v", tc.path, tc.vers, err)
			}
			if got != tc.want {
				t.Errorf("fixVersion(%q, %q) = %q, want %q", tc.path, tc.vers, got, tc.want)
			}
			_, pathMajor, ok := mod.SplitPathVersion(tc.path)
			if ok {
				if err := mod.CheckPathMajor(got, pathMajor); err != nil {
					t.Errorf("CheckPathMajor(%q, %q) failed: %v", got, pathMajor, err)
				}
			}
		})
	}
}

func TestModFile(t *testing.T) {
	t.Run("valid go.mod", func(t *testing.T) {
		dir := t.TempDir()
		content := "module example.com/valid\n\ngo 1.26.0\n\nrequire example.com/dep v1.0.0\n"
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := modFile(dir)
		if err != nil {
			t.Fatalf("modFile unexpected error: %v", err)
		}
		if f.Module == nil || f.Module.Mod.Path != "example.com/valid" {
			t.Fatalf("unexpected module: %+v", f.Module)
		}
	})

	t.Run("untidy commit hash", func(t *testing.T) {
		dir := t.TempDir()
		content := "module example.com/untidy\n\ngo 1.26.0\n\nrequire example.com/dep de9af12e0161b51eb708539ec9d9c67087fc872e\n"
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := modFile(dir)
		if err != nil {
			t.Fatalf("modFile unexpected error: %v", err)
		}
		if len(f.Require) != 1 || f.Require[0].Mod.Version != "v0.0.1" {
			t.Fatalf("unexpected require: %+v", f.Require)
		}
	})

	t.Run("ignore directive Go 1.25+", func(t *testing.T) {
		dir := t.TempDir()
		content := "module example.com/ignore\n\ngo 1.25.0\n\nignore ./tmp\n"
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := modFile(dir)
		if err != nil {
			t.Fatalf("modFile unexpected error on ignore directive: %v", err)
		}
		if f.Module == nil || f.Module.Mod.Path != "example.com/ignore" {
			t.Fatalf("unexpected module: %+v", f.Module)
		}
	})

	t.Run("invalid syntax", func(t *testing.T) {
		dir := t.TempDir()
		content := "module example.com/invalid\n\ninvalid ( syntax )\n"
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := modFile(dir); err == nil {
			t.Fatal("expected error for invalid go.mod, got nil")
		}
	})

	t.Run("missing file", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := modFile(dir); err == nil {
			t.Fatal("expected error for missing go.mod, got nil")
		}
	})
}

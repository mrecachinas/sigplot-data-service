package sds

import (
	"path/filepath"
	"testing"
)

func TestResolvePath(t *testing.T) {
	base := filepath.Join("testdata", "root")
	tests := []struct {
		name     string
		userPath string
		wantErr  bool
	}{
		{name: "empty", userPath: ""},
		{name: "nested", userPath: "dir/file.tmp"},
		{name: "clean", userPath: "dir//file.tmp"},
		{name: "parent", userPath: "../secret", wantErr: true},
		{name: "nested parent", userPath: "dir/../file.tmp", wantErr: true},
		{name: "absolute", userPath: "/etc/hosts", wantErr: true},
		{name: "backslash parent", userPath: `dir\..\secret`, wantErr: true},
		{name: "nul", userPath: "file\x00.tmp", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolvePath(base, tt.userPath)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ResolvePath(%q) returned nil error", tt.userPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolvePath(%q) error = %v", tt.userPath, err)
			}
			rel, err := filepath.Rel(mustAbs(t, base), got)
			if err != nil {
				t.Fatalf("filepath.Rel error = %v", err)
			}
			if rel == ".." || rel == "."+string(filepath.Separator)+".." {
				t.Fatalf("ResolvePath(%q) escaped base: %q", tt.userPath, got)
			}
		})
	}
}

func TestObjectListPrefix(t *testing.T) {
	tests := []struct {
		name     string
		base     string
		userPath string
		want     string
		wantErr  bool
	}{
		{name: "root", want: ""},
		{name: "base only", base: "data", want: "data/"},
		{name: "subdir", userPath: "subdir", want: "subdir/"},
		{name: "base subdir", base: "data", userPath: "subdir", want: "data/subdir/"},
		{name: "trailing slash", userPath: "subdir/", want: "subdir/"},
		{name: "sibling prefix", userPath: "foo", want: "foo/"},
		{name: "parent rejected", userPath: "../secret", wantErr: true},
		{name: "nested parent rejected", userPath: "foo/../bar", wantErr: true},
		{name: "absolute rejected", userPath: "/secret", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ObjectListPrefix(tt.base, tt.userPath)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ObjectListPrefix(%q, %q) returned nil error", tt.base, tt.userPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("ObjectListPrefix(%q, %q) error = %v", tt.base, tt.userPath, err)
			}
			if got != tt.want {
				t.Fatalf("ObjectListPrefix(%q, %q) = %q, want %q", tt.base, tt.userPath, got, tt.want)
			}
		})
	}
}

func BenchmarkResolvePath(b *testing.B) {
	base := b.TempDir()
	for i := 0; i < b.N; i++ {
		if _, err := ResolvePath(base, "dir/file.tmp"); err != nil {
			b.Fatal(err)
		}
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

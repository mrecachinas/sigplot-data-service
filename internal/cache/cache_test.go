package cache

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFileNameIsUnique(t *testing.T) {
	tile := "/sds/rdstile/100/100/1/1/%s/data/file.tmp"
	items := [][]string{
		// These lost their slashes and dots, and shared a name, before.
		{fmt.Sprintf(tile, "1/10")},
		{fmt.Sprintf(tile, "11/0")},
		{"server", "bucket", "run/11.tmp"},
		{"server", "bucket", "run1/1.tmp"},
		{"ab", "c"},
		{"a", "bc"},
		{"a", "b", "c"},
		{"/" + strings.Repeat("long/", 200)},
	}
	seen := make(map[string][]string)
	for _, parts := range items {
		name := FileName(parts...)
		if other, ok := seen[name]; ok {
			t.Errorf("%q and %q share a name", parts, other)
		}
		seen[name] = parts
		if len(name) > 100 || strings.ContainsAny(name, `/\`) {
			t.Errorf("FileName(%q) = %q, not a safe file name", parts, name)
		}
	}
}

func TestPutAndGet(t *testing.T) {
	// Location has no trailing slash, which used to break reads.
	dir := t.TempDir()
	want := []byte("some data")
	if err := (&Cache{Location: dir}).PutItemInCache("sds_a", OutputDir, want); err != nil {
		t.Fatal(err)
	}

	// A new Cache has nothing in memory, so its first read is from disk.
	c := &Cache{Location: dir}
	for _, from := range []string{"disk", "memory"} {
		got, err := c.GetDataFromCache("sds_a", OutputDir)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("from %s: got %q, %v; want %q", from, got, err, want)
		}
		_ = os.RemoveAll(filepath.Join(dir, OutputDir))
	}

	if _, err := c.GetDataFromCache("sds_missing", OutputDir); err == nil {
		t.Error("no error for a missing item")
	}
}

func TestPutFileInCacheLeavesNothingBehindOnFailure(t *testing.T) {
	c := &Cache{Location: t.TempDir()}
	if err := c.PutFileInCache("sds_a", ObjectDir, strings.NewReader("cut sho"), 10); err == nil {
		t.Error("no error for a short file")
	}
	entries, err := os.ReadDir(filepath.Join(c.Location, ObjectDir))
	if err != nil || len(entries) != 0 {
		t.Errorf("left behind %v, %v", entries, err)
	}
}

func TestFilesAppearOnlyWhenComplete(t *testing.T) {
	c := &Cache{Location: t.TempDir()}
	want := bytes.Repeat([]byte("x"), 128*1024)
	put := func() error {
		return c.PutFileInCache("sds_a", ObjectDir, bytes.NewReader(want), int64(len(want)))
	}
	if err := put(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		defer close(done)
		for range 100 {
			if err := put(); err != nil {
				done <- err
				return
			}
		}
	}()
	for range 100 {
		file, err := c.GetFileFromCache("sds_a", ObjectDir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil || len(got) != len(want) {
			t.Fatalf("read %d bytes, %v; want %d", len(got), err, len(want))
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMemoryCacheDropsLeastRecentlyUsed(t *testing.T) {
	var m memoryCache
	key := func(name string) memoryKey { return memoryKey{OutputDir, name} }
	m.set(key("a"), make([]byte, memoryLimit/2))
	m.set(key("b"), make([]byte, memoryLimit/2))
	m.get(key("a"))
	m.set(key("too big"), make([]byte, memoryLimit+1))
	m.set(key("c"), make([]byte, memoryLimit/2))
	for name, want := range map[string]bool{"a": true, "b": false, "c": true, "too big": false} {
		if _, got := m.get(key(name)); got != want {
			t.Errorf("%s in memory: %v, want %v", name, got, want)
		}
	}
	if m.size != memoryLimit {
		t.Errorf("size = %d, want %d", m.size, memoryLimit)
	}
}

func TestCheckCacheOnceRemovesOldestFirst(t *testing.T) {
	dir := t.TempDir()
	for name, age := range map[string]time.Duration{
		"sds_oldest":           4 * time.Hour,
		"sds_a" + tempMarker:   3 * time.Hour, // left by a crash
		"sds_older":            2 * time.Hour,
		"sds_b" + tempMarker:   time.Minute, // still being written
		"sds_newest":           0,
		"something else in it": 5 * time.Hour,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
			t.Fatal(err)
		}
		modified := time.Now().Add(-age)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkCacheOnce(dir, 20); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	want := []string{"sds_b" + tempMarker, "sds_newest", "sds_older", "something else in it"}
	if !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

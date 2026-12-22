package sds

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
	"github.com/spectriclabs/sigplot-data-service/internal/miniotest"
)

func testConfig(t *testing.T, useCache bool, locations ...config.Location) (*config.Config, *cache.Cache) {
	return &config.Config{UseCache: useCache, LocationDetails: locations}, &cache.Cache{Location: t.TempDir()}
}

func readSource(t *testing.T, cfg *config.Config, sdsCache *cache.Cache, location, path string) string {
	t.Helper()
	source, err := FindSource(t.Context(), cfg, sdsCache, location, path)
	if err != nil {
		t.Fatalf("FindSource(%s, %s): %v", location, path, err)
	}
	file, err := source.Open()
	if err != nil {
		t.Fatalf("Open(%s, %s): %v", location, path, err)
	}
	defer closeQuietly(file)
	contents, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}

func TestLocalSourceIDFollowsTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tmp")
	cfg, sdsCache := testConfig(t, true, config.Location{LocationName: "local", LocationType: "localFile", Path: dir})
	write := func(contents string, modified time.Time) string {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
		source, err := FindSource(t.Context(), cfg, sdsCache, "local", "a.tmp")
		if err != nil {
			t.Fatal(err)
		}
		return source.ID
	}

	now := time.Now()
	original := write("aaaa", now)
	if write("aaaa", now) != original {
		t.Error("ID changed without the file changing")
	}
	if write("bbbb", now.Add(time.Millisecond)) == original {
		t.Error("ID stayed the same after a rewrite")
	}
	if write("aaaaa", now) == original {
		t.Error("ID stayed the same after a resize")
	}
}

func TestLocalSourceErrorsHideTheServerPath(t *testing.T) {
	dir := t.TempDir()
	cfg, sdsCache := testConfig(t, true, config.Location{LocationName: "local", LocationType: "localFile", Path: dir})
	for _, path := range []string{"missing.tmp", ""} {
		_, err := FindSource(t.Context(), cfg, sdsCache, "local", path)
		if err == nil {
			t.Errorf("no error for %q", path)
		} else if strings.Contains(err.Error(), dir) {
			t.Errorf("error for %q gives away the path: %v", path, err)
		}
	}
}

func TestMinioSourcesStaySeparate(t *testing.T) {
	first := miniotest.New(t, map[string]string{
		"data/run1/1.tmp": "run1/1",
		"data/run/11.tmp": "run/11",
		"data/same.tmp":   "first server",
	})
	second := miniotest.New(t, map[string]string{"data/same.tmp": "second server"})
	for _, useCache := range []bool{true, false} {
		cfg, sdsCache := testConfig(t, useCache, first.Location("first", "data"), second.Location("second", "data"))
		for range 2 { // the second time around comes from the cache
			for _, object := range [][3]string{
				{"first", "run1/1.tmp", "run1/1"},
				{"first", "run/11.tmp", "run/11"},
				{"first", "same.tmp", "first server"},
				{"second", "same.tmp", "second server"},
			} {
				if got := readSource(t, cfg, sdsCache, object[0], object[1]); got != object[2] {
					t.Errorf("cache %v: %s in %s = %q, want %q", useCache, object[1], object[0], got, object[2])
				}
			}
		}
	}
}

func TestMinioSourceFollowsTheObject(t *testing.T) {
	server := miniotest.New(t, map[string]string{"data/a.tmp": "old"})
	cfg, sdsCache := testConfig(t, true, server.Location("minio", "data"))
	if got := readSource(t, cfg, sdsCache, "minio", "a.tmp"); got != "old" {
		t.Fatalf("got %q", got)
	}

	server.Put("data/a.tmp", "new")
	expireObjectInfos()
	if got := readSource(t, cfg, sdsCache, "minio", "a.tmp"); got != "new" {
		t.Errorf("got %q after the object changed, want %q", got, "new")
	}
}

func TestMinioSourceIsDownloadedOnce(t *testing.T) {
	server := miniotest.New(t, map[string]string{"data/a.tmp": "contents"})
	server.Delay = 50 * time.Millisecond
	cfg, sdsCache := testConfig(t, true, server.Location("minio", "data"))
	var wg sync.WaitGroup
	for range 25 {
		wg.Go(func() {
			if got := readSource(t, cfg, sdsCache, "minio", "a.tmp"); got != "contents" {
				t.Errorf("got %q", got)
			}
		})
	}
	wg.Wait()
	if got := server.Downloads(); got != 1 {
		t.Errorf("downloaded %d times for 25 requests, want 1", got)
	}
}

func TestMinioSourceWithoutAWorkingCache(t *testing.T) {
	server := miniotest.New(t, map[string]string{"data/a.tmp": "contents"})
	cfg, _ := testConfig(t, true, server.Location("minio", "data"))
	notADirectory := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADirectory, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := readSource(t, cfg, &cache.Cache{Location: notADirectory}, "minio", "a.tmp"); got != "contents" {
		t.Errorf("got %q", got)
	}
}

func TestMinioSourceErrors(t *testing.T) {
	server := miniotest.New(t, map[string]string{"data/secret.tmp": "secret"})
	server.Deny("data/secret.tmp")
	cfg, sdsCache := testConfig(t, true, server.Location("minio", "data"))
	for _, path := range []string{"missing.tmp", "secret.tmp", "../data/secret.tmp"} {
		if _, err := FindSource(t.Context(), cfg, sdsCache, "minio", path); err == nil {
			t.Errorf("no error for %s", path)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(sdsCache.Location, cache.ObjectDir)); len(entries) != 0 {
		t.Errorf("cached %v", entries)
	}
}

func expireObjectInfos() {
	objectInfos.Lock()
	defer objectInfos.Unlock()
	clear(objectInfos.known)
}

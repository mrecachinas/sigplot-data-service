package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spectriclabs/sigplot-data-service/internal/miniotest"
	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

func TestLocationsHideCredentialsAndPaths(t *testing.T) {
	minio := miniotest.New(t, nil).Location("bucket", "data")
	e, _ := testServer(t, local("dir", "/some/dir"), minio)
	got := strings.TrimSpace(get(t, e, "/sds/fs").Body.String())
	want := `[{"location_name":"dir","location_type":"localFile"},{"location_name":"bucket","location_type":"minio"}]`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestRawFiles(t *testing.T) {
	dir := t.TempDir()
	const contents = "0123456789"
	if err := os.WriteFile(filepath.Join(dir, "a.tmp"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	server := miniotest.New(t, map[string]string{"data/a.tmp": contents})
	e, _ := testServer(t, local("local", dir), server.Location("minio", "data"))

	for _, url := range []string{"/sds/fs/local/a.tmp", "/sds/fs/minio/a.tmp"} {
		t.Run(url, func(t *testing.T) {
			full := get(t, e, url)
			if got := full.Body.String(); got != contents {
				t.Errorf("got %q", got)
			}
			if got := full.Header().Get("Content-Type"); got != "application/bluefile" {
				t.Errorf("Content-Type = %q", got)
			}

			head := request(e, http.MethodHead, url)
			if got := head.Header().Get("Content-Length"); head.Code != http.StatusOK || got != "10" || head.Body.Len() != 0 {
				t.Errorf("HEAD: %d, Content-Length %q, %d byte body", head.Code, got, head.Body.Len())
			}
			part := request(e, http.MethodGet, url, "Range", "bytes=2-4")
			if part.Code != http.StatusPartialContent || part.Body.String() != "234" {
				t.Errorf("range: %d %q", part.Code, part.Body)
			}
			again := request(e, http.MethodGet, url, "If-None-Match", full.Header().Get("ETag"))
			if again.Code != http.StatusNotModified {
				t.Errorf("unchanged file: %d, want %d", again.Code, http.StatusNotModified)
			}
		})
	}
}

func TestListings(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b.tmp", "a.tmp", "sub/c.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	server := miniotest.New(t, map[string]string{
		"data/b.tmp": "b", "data/a.tmp": "a", "data/sub/c.tmp": "c",
		"data/sub/empty/": "", // how S3 clients make an empty directory
	})
	e, _ := testServer(t, local("local", dir), server.Location("minio", "data"), server.Location("empty", "nothing"))

	list := func(url string) []string {
		var files []sds.File
		if err := json.Unmarshal(get(t, e, url).Body.Bytes(), &files); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if files == nil {
			t.Errorf("%s: null instead of an empty list", url)
		}
		var got []string
		for _, file := range files {
			got = append(got, file.Filename+" "+file.Type)
		}
		slices.Sort(got)
		return got
	}
	for url, want := range map[string][]string{
		"/":          {"a.tmp file", "b.tmp file", "sub directory"},
		"/sub":       {"c.tmp file", "empty directory"},
		"/sub/":      {"c.tmp file", "empty directory"},
		"/sub/empty": nil,
	} {
		for _, location := range []string{"local", "minio"} {
			if got := list("/sds/fs/" + location + url); !slices.Equal(got, want) {
				t.Errorf("%s%s = %q, want %q", location, url, got, want)
			}
		}
	}
	if got := list("/sds/fs/empty/"); got != nil {
		t.Errorf("empty bucket = %q", got)
	}
}

func TestFileErrors(t *testing.T) {
	dir := t.TempDir()
	server := miniotest.New(t, map[string]string{"data/secret.tmp": "secret"})
	server.Deny("data/secret.tmp")
	e, _ := testServer(t, local("local", dir), server.Location("minio", "data"))
	for url, want := range map[string]int{
		"/sds/fs/nowhere/a.tmp":    http.StatusBadRequest,
		"/sds/fs/local/a.tmp":      http.StatusBadRequest,
		"/sds/fs/local/../x":       http.StatusBadRequest,
		"/sds/fs/local/a/../../x":  http.StatusBadRequest,
		"/sds/fs/local//etc/hosts": http.StatusBadRequest,
		`/sds/fs/local/a\..\x`:     http.StatusBadRequest,
		"/sds/hdr/local/../x.tmp":  http.StatusBadRequest,
		"/sds/fs/minio/../x":       http.StatusBadRequest,
		// These looked like empty directories before.
		"/sds/fs/minio/missing.tmp": http.StatusNotFound,
		"/sds/fs/minio/missing/":    http.StatusNotFound,
		"/sds/fs/minio/secret.tmp":  http.StatusForbidden,
	} {
		rec := request(e, http.MethodGet, url)
		if rec.Code != want {
			t.Errorf("GET %s: %d %s, want %d", url, rec.Code, rec.Body, want)
		}
		if strings.Contains(rec.Body.String(), dir) {
			t.Errorf("GET %s gives away the server's path: %s", url, rec.Body)
		}
	}
}

func BenchmarkRawFile(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.tmp"), make([]byte, 1<<20), 0600); err != nil {
		b.Fatal(err)
	}
	e, _ := testServer(b, local("local", dir))
	b.ReportAllocs()
	for b.Loop() {
		get(b, e, "/sds/fs/local/a.tmp")
	}
}

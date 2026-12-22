package api

import (
	"bytes"
	"encoding/binary"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Every test here goes through the cache, so each checks a repeat request too.

func TestTilesDontShareCacheEntries(t *testing.T) {
	dir := t.TempDir()
	// Each 100x100 tile has its own value.
	writeBlue(t, filepath.Join(dir, "a.tmp"), "SB", 1200, ramp[int8](1200*1100, func(i int) float64 {
		return float64(i%1200/100*7+i/1200/100*3) - 60
	}))
	e, a := testServer(t, local("local", dir))
	for range 2 {
		for tile, want := range map[string]int8{"1/10": 1*7 + 10*3 - 60, "11/0": 11*7 - 60, "1/1": 7 + 3 - 60} {
			rec := get(t, e, "/sds/rdstile/100/100/1/1/"+tile+"/local/a.tmp?outfmt=SB")
			if got := int8(rec.Body.Bytes()[0]); got != want {
				t.Errorf("tile %s = %d, want %d", tile, got, want)
			}
		}
		a.Wait()
	}
}

func TestPlotsFollowTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tmp")
	e, a := testServer(t, local("local", dir))
	for i, value := range []float64{1, 9} {
		writeBlue(t, path, "SB", 100, ramp[int8](100*100, func(int) float64 { return value }))
		modified := time.Now().Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
		rec := get(t, e, "/sds/rds/0/0/100/100/10/10/local/a.tmp?outfmt=SB")
		a.Wait()
		if got := rec.Body.Bytes()[0]; got != byte(value) {
			t.Errorf("got %d after writing %v", got, value)
		}
	}
}

func TestPlotsWithoutAWorkingCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tmp")
	writeBlue(t, path, "SB", 100, make([]int8, 100*100))
	e, _ := testServerWithCache(t, path, local("local", dir)) // a file, not a directory
	for _, url := range []string{
		"/sds/rds/0/0/100/100/10/10/local/a.tmp",
		"/sds/rdsxcut/0/0/100/1/10/10/local/a.tmp",
		"/sds/rdstile/100/100/1/1/0/0/local/a.tmp",
	} {
		get(t, e, url)
	}
}

func TestCachedResponsesAreIdentical(t *testing.T) {
	e, a := testServer(t, local("data", "../../tests/data"))
	for _, url := range []string{
		"/sds/rds/0/0/60/60/30/30/data/mydata_SB_60_60.tmp",
		"/sds/rdsxcut/0/5/60/6/30/30/data/mydata_SB_60_60.tmp",
		"/sds/rdsycut/5/0/6/60/30/30/data/mydata_SB_60_60.tmp",
		"/sds/rdstile/100/100/1/1/0/0/data/mydata_SB_60_60.tmp",
		"/sds/lds/0/500/100/100/data/stairstep.tmp",
	} {
		first := get(t, e, url)
		a.Wait()
		second := get(t, e, url)
		if !bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
			t.Errorf("%s: a different body from the cache", url)
		}
		for name := range first.Header() {
			if first.Header().Get(name) != second.Header().Get(name) {
				t.Errorf("%s: %s = %q from the cache, was %q", url, name, second.Header().Get(name), first.Header().Get(name))
			}
		}
	}
}

func TestOutputSizeLimit(t *testing.T) {
	e, _ := testServer(t, local("data", "../../tests/data"))
	for _, url := range []string{
		"/sds/rds/0/0/10/10/4097/10/data/mydata_SB_60_60.tmp",
		"/sds/rds/0/0/10/10/10/4097/data/mydata_SB_60_60.tmp",
		"/sds/rdsxcut/0/0/10/1/10/4097/data/mydata_SB_60_60.tmp",
		"/sds/lds/0/10/4097/10/data/stairstep.tmp",
	} {
		if rec := request(e, http.MethodGet, url); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: %d, want %d", url, rec.Code, http.StatusBadRequest)
		}
	}
}

func TestZRangeNeedsBothEnds(t *testing.T) {
	e, _ := testServer(t, local("data", "../../tests/data"))
	for query, want := range map[string]string{
		"":               "10",
		"zmin=0":         "10",
		"zmin=&zmax=":    "10",
		"zmin=0&zmax=0":  "0",
		"zmin=-1&zmax=5": "5",
	} {
		rec := get(t, e, "/sds/rds/0/0/10/10/10/10/data/mydata_SB_60_60.tmp?"+query)
		if got := rec.Header().Get("zmax"); got != want {
			t.Errorf("%q: zmax = %s, want %s", query, got, want)
		}
	}
}

func TestTileOptionsKeepOtherDefaults(t *testing.T) {
	e, _ := testServer(t, local("data", "../../tests/data"))
	for _, query := range []string{"", "colormap=Greyscale", "transform=max", "zmin=1&zmax=5", "cxmode=Ma"} {
		rec := get(t, e, "/sds/rdstile/100/100/1/1/0/0/data/mydata_SB_60_60.tmp?"+query)
		if got, want := rec.Body.Len(), 60*60*4; got != want {
			t.Errorf("%q: %d bytes, want %d of RGBA", query, got, want)
		}
	}
}

func TestFileNames(t *testing.T) {
	dir := t.TempDir()
	names := []string{"plain", "a b", "a+b", "a,b", "a&b", "a=b", "a:b", "a@b", "a;b", "a$b", "100%", "a#b", "a?b", "a%2Fb", "\u00fc", "2026-12-22T12:00:00"}
	for _, name := range names {
		writeBlue(t, filepath.Join(dir, "sub dir:1", name+".tmp"), "SB", 100, make([]int8, 100*100))
	}
	e, _ := testServer(t, local("my data:1", dir))
	// Browsers escape more than Go does, so try both.
	escapes := map[string]func(string) string{
		"browser": func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") },
		"Go":      url.PathEscape,
	}
	for _, name := range names {
		for by, escape := range escapes {
			path := escape("my data:1") + "/" + escape("sub dir:1") + "/" + escape(name+".tmp")
			for _, endpoint := range []string{"/sds/fs/", "/sds/hdr/", "/sds/rds/0/0/10/10/5/5/", "/sds/rdstile/100/100/1/1/0/0/", "/sds/rdsxcut/0/0/10/1/5/5/"} {
				if rec := request(e, http.MethodGet, endpoint+path); rec.Code != http.StatusOK {
					t.Errorf("%q escaped by %s: %s: %d %s", name, by, endpoint, rec.Code, rec.Body)
				}
			}
		}
	}

	// Decoding must not open a way out of the location.
	for _, path := range []string{"..%2f..%2fetc%2fhosts", "%2e%2e/%2e%2e/etc/hosts", "%2fetc%2fhosts", "..%5c..%5cetc", "a%00.tmp"} {
		if rec := request(e, http.MethodGet, "/sds/fs/my%20data%3A1/"+path); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want %d", path, rec.Code, http.StatusBadRequest)
		}
	}
}

func TestUnknownPathsAreNotFound(t *testing.T) {
	e, _ := testServer(t, local("data", "../../tests/data"))
	for path, want := range map[string]int{
		"/sds/fs/":     http.StatusOK, // as the README says
		"/sds/fs/data": http.StatusOK,
		"/sds":         http.StatusNotFound,
		"/sds/nope":    http.StatusNotFound,
		"/sds/nope/0/0/10/10/5/5/data/mydata_SB_60_60.tmp": http.StatusNotFound,
	} {
		if rec := request(e, http.MethodGet, path); rec.Code != want {
			t.Errorf("GET %s: %d, want %d", path, rec.Code, want)
		}
	}
}

// Each of these either crashed the server or made it use gigabytes.
func TestHostileRequests(t *testing.T) {
	dir := t.TempDir()
	writeBlue(t, filepath.Join(dir, "packed.tmp"), "SP", 200, bytes.Repeat([]byte{0xA5}, 200*200/8))
	writeBlue(t, filepath.Join(dir, "unknown.tmp"), "SX", 100, make([]byte, 100*100*8))
	writeBlue(t, filepath.Join(dir, "small.tmp"), "SB", 990, make([]int8, 990000))
	e, _ := testServer(t, local("local", dir))
	wraps := strconv.FormatUint((math.MaxUint64-115)/100, 10) // times 100 is -116
	for path, want := range map[string]int{
		"/sds/rdstile/100/100/1/1/" + wraps + "/0/local/packed.tmp":                http.StatusBadRequest,
		"/sds/rdstile/100/100/1/1/0/" + wraps + "/local/packed.tmp":                http.StatusBadRequest,
		"/sds/rdstile/100/100/1/1/0/0/local/unknown.tmp?zmin=0&zmax=1":             http.StatusBadRequest,
		"/sds/rds/0/0/10/10/10/10/local/unknown.tmp?zmin=0&zmax=1":                 http.StatusBadRequest,
		"/sds/rds/0/0/10/10/10/10/local/small.tmp?zmin=NaN&zmax=1":                 http.StatusBadRequest,
		"/sds/rds/0/0/10/10/10/10/local/small.tmp?zmin=0&zmax=Inf":                 http.StatusBadRequest,
		"/sds/rds/0/0/10/10/10/10/local/small.tmp?subsize=999999999999":            http.StatusBadRequest,
		"/sds/rds/9223372036854775806/0/9223372036854775807/1/1/1/local/small.tmp": http.StatusBadRequest,
		"/sds/rds/0/0/1/10/1/10/local/small.tmp?subsize=1":                         http.StatusOK,
	} {
		if rec := request(e, http.MethodGet, path); rec.Code != want {
			t.Errorf("GET %s: %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
}

func TestInfinitiesDontBreakPlots(t *testing.T) {
	dir := t.TempDir()
	writeBlue(t, filepath.Join(dir, "a.tmp"), "SF", 100, ramp[float32](100*100, func(i int) float64 {
		if i == 5050 {
			return math.Inf(1)
		}
		return float64(i % 11)
	}))
	e, _ := testServer(t, local("local", dir))
	rec := get(t, e, "/sds/rds/0/0/100/100/100/100/local/a.tmp")
	if zmin, zmax := rec.Header().Get("zmin"), rec.Header().Get("zmax"); zmin != "0" || zmax != "10" {
		t.Errorf("range is %s to %s, want 0 to 10", zmin, zmax)
	}
	pixel := func(i int) [4]byte { return [4]byte(rec.Body.Bytes()[4*i:]) }
	if pixel(5050) != pixel(10) {
		t.Errorf("infinity is %v, want the same as the highest value, %v", pixel(5050), pixel(10))
	}
}

// The range is found once per file, so it has to be the right file's.
func TestSameNameInTwoLocations(t *testing.T) {
	one, two := t.TempDir(), t.TempDir()
	writeBlue(t, filepath.Join(one, "a.tmp"), "SF", 100, ramp[float32](100*100, func(i int) float64 { return float64(i % 11) }))
	writeBlue(t, filepath.Join(two, "a.tmp"), "SF", 100, ramp[float32](100*100, func(i int) float64 { return 1000 + float64(i%11) }))
	e, _ := testServer(t, local("one", one), local("two", two))
	for location, want := range map[string]string{"one": "10", "two": "1010"} {
		if got := get(t, e, "/sds/rds/0/0/100/100/10/10/"+location+"/a.tmp").Header().Get("zmax"); got != want {
			t.Errorf("%s: zmax is %s, want %s", location, got, want)
		}
	}
}

func TestHeadersKeepSmallNumbers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tmp")
	writeBlue(t, path, "SF", 200, ramp[float32](200*100, func(i int) float64 { return float64(i%2) * 0.25e-7 }))
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 1 GHz samples, so 1 ns apart. This is where the header keeps xdelta.
	binary.LittleEndian.PutUint64(contents[264:], math.Float64bits(1e-9))
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	e, _ := testServer(t, local("local", dir))
	rec := get(t, e, "/sds/rdstile/100/100/1/1/1/0/local/a.tmp")
	for name, want := range map[string]float64{"filexdelta": 1e-9, "xmin": 100e-9, "xmax": 200e-9, "zmax": 0.25e-7} {
		got, err := strconv.ParseFloat(rec.Header().Get(name), 64)
		if err != nil || math.Abs(got-want) > want*1e-6 {
			t.Errorf("%s = %q, want %g", name, rec.Header().Get(name), want)
		}
	}
}

func BenchmarkPlots(b *testing.B) {
	dir := b.TempDir()
	writeBlue(b, filepath.Join(dir, "a.tmp"), "SF", 2000, ramp[float32](2000*2000, func(i int) float64 { return float64(i % 97) }))
	e, a := testServer(b, local("local", dir))
	a.Cfg.UseCache = false
	for name, url := range map[string]string{
		"tile": "/sds/rdstile/500/500/2/2/0/0/local/a.tmp",
		"view": "/sds/rds/0/0/2000/2000/1000/600/local/a.tmp",
		"xcut": "/sds/rdsxcut/0/1000/2000/1001/1000/600/local/a.tmp",
		"ycut": "/sds/rdsycut/1000/0/1001/2000/1000/600/local/a.tmp",
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				get(b, e, url)
			}
		})
	}
}

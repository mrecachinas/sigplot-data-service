package api

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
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
		"":               "10.000000",
		"zmin=0":         "10.000000",
		"zmin=0&zmax=0":  "0.000000",
		"zmin=-1&zmax=5": "5.000000",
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

package api

import (
	"encoding/binary"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func testServer(t testing.TB, locations ...config.Location) (*echo.Echo, *API) {
	return testServerWithCache(t, t.TempDir(), locations...)
}

func testServerWithCache(t testing.TB, cacheLocation string, locations ...config.Location) (*echo.Echo, *API) {
	a := NewSDSAPI(&config.Config{
		UseCache:         true,
		CacheLocation:    cacheLocation,
		MaxBytesZminZmax: 1000000,
		LocationDetails:  locations,
	})
	t.Cleanup(a.Wait) // before the cache is deleted
	e := echo.New()
	e.Logger.SetOutput(io.Discard)
	e.GET("/sds/fs", a.GetFileLocations)
	e.Match([]string{http.MethodGet, http.MethodHead}, "/sds/fs/:location/*", a.GetFileOrDirectory)
	e.GET("/sds/hdr/:location/*", a.GetBluefileHeader)
	e.GET("/sds/rdstile/:tileXsize/:tileYsize/:decXMode/:decYMode/:tileX/:tileY/:location/*", a.GetRDSTile)
	e.GET("/sds/:cuttype/:x1/:y1/:x2/:y2/:outxsize/:outysize/:location/*", a.GetRDSXYCut)
	e.GET("/sds/lds/:x1/:x2/:outxsize/:outzsize/:location/*", a.GetLDS)
	return e, a
}

func local(name, dir string) config.Location {
	return config.Location{LocationName: name, LocationType: "localFile", Path: dir}
}

func request(e *echo.Echo, method, url string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, nil)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func get(t testing.TB, e *echo.Echo, url string) *httptest.ResponseRecorder {
	t.Helper()
	rec := request(e, http.MethodGet, url)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", url, rec.Code, rec.Body)
	}
	return rec
}

// writeBlue makes a BLUE file. Files with rows are type 2000, others 1000.
func writeBlue(t testing.TB, path, format string, rowLength int, data any) {
	t.Helper()
	header := bluefile.BlueHeader{
		Version:   [4]byte([]byte("BLUE")),
		HeadRep:   [4]byte([]byte("EEEI")),
		DataRep:   [4]byte([]byte("EEEI")),
		DataStart: 512,
		DataSize:  float64(binary.Size(data)),
		FileType:  1000,
		Format:    [2]byte([]byte(format)),
		Xdelta:    1,
		Ydelta:    1,
	}
	if rowLength > 0 {
		header.FileType = 2000
		header.Subsize = int32(rowLength)
	}
	contents, err := binary.Append(nil, binary.LittleEndian, header)
	if err == nil {
		contents, err = binary.Append(append(contents, make([]byte, 512-len(contents))...), binary.LittleEndian, data)
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0755)
	}
	if err == nil {
		err = os.WriteFile(path, contents, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func ramp[T int8 | float32 | float64](n int, value func(i int) float64) []T {
	data := make([]T, n)
	for i := range data {
		data[i] = T(value(i))
	}
	return data
}

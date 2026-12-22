package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

// plot is a rendered response.
type plot struct {
	headers map[string]string
	data    []byte
}

// plotHeaders are the headers that scripts on other sites may read.
const plotHeaders = "outxsize,outysize,outzsize,zmin,zmax,filexstart,filexdelta,fileystart,fileydelta,xmin,xmax,ymin,ymax"

// respond answers a request for a plot from the cache if it can. If not, it
// reads the file's header, calls render to draw the plot and caches it.
func (a *API) respond(c echo.Context, r *sds.RdsRequest, render func() ([]byte, error)) error {
	if !sds.IsBlueFile(r.FileName) {
		return badRequest(c, fmt.Errorf("invalid file type: %s", r.FileName))
	}
	locationName, err := pathParam(c, "location")
	if err != nil {
		return badRequest(c, err)
	}
	source, err := sds.FindSource(c.Request().Context(), a.Cfg, a.Cache, locationName, r.FileName)
	if err != nil {
		return badRequest(c, err)
	}

	cacheFileName := cache.FileName(c.Request().URL.String(), source.ID)
	p, ok := a.getCached(cacheFileName)
	if !ok {
		start := time.Now()
		if p, err = draw(r, source, render); err != nil {
			return badRequest(c, err)
		}
		c.Logger().Infof("Drew %d bytes from %s in %s", len(p.data), r.FileName, time.Since(start))
		a.putCached(cacheFileName, p)
	}

	header := c.Response().Header()
	header.Set(echo.HeaderAccessControlExposeHeaders, plotHeaders)
	for name, value := range p.headers {
		header.Set(name, value)
	}
	return c.Blob(http.StatusOK, "application/binary", p.data)
}

func draw(r *sds.RdsRequest, source *sds.Source, render func() ([]byte, error)) (plot, error) {
	file, err := source.Open()
	if err != nil {
		return plot{}, err
	}
	defer func() { _ = file.Close() }()
	r.Reader = file
	r.Source = source.ID
	if err := r.ProcessBlueFileHeader(); err != nil {
		return plot{}, err
	}
	data, err := render()
	if err != nil {
		return plot{}, err
	}
	return plot{describe(r), data}, nil
}

// describe says what is in a plot, and where it belongs on the file's axes.
func describe(r *sds.RdsRequest) map[string]string {
	x := func(column int) float64 { return r.Filexstart + r.Filexdelta*float64(column) }
	y := func(row int) float64 { return r.Fileystart + r.Fileydelta*float64(row) }
	// Keep every digit. Rounding to 6 decimals turned sample times in a fast
	// recording into zeros, and SigPlot places tiles by these.
	number := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return map[string]string{
		"outxsize":   strconv.Itoa(r.Outxsize),
		"outysize":   strconv.Itoa(r.Outysize),
		"outzsize":   strconv.Itoa(r.Outzsize),
		"zmin":       number(r.Zmin),
		"zmax":       number(r.Zmax),
		"filexstart": number(r.Filexstart),
		"filexdelta": number(r.Filexdelta),
		"fileystart": number(r.Fileystart),
		"fileydelta": number(r.Fileydelta),
		"xmin":       number(x(r.Xstart)),
		"xmax":       number(x(r.Xstart + r.Xsize)),
		"ymin":       number(y(r.Ystart)),
		"ymax":       number(y(r.Ystart + r.Ysize)),
	}
}

func (a *API) drawRaster(r *sds.RdsRequest) ([]byte, error) {
	if err := a.setRange(r); err != nil {
		return nil, err
	}
	return sds.ProcessRequest(*r)
}

func (a *API) drawLine(r *sds.RdsRequest, cutType string) ([]byte, error) {
	if err := a.setRange(r); err != nil {
		return nil, err
	}
	return sds.ProcessLineRequest(*r, cutType)
}

func (a *API) setRange(r *sds.RdsRequest) error {
	if r.Zset {
		return nil
	}
	return r.FindZminMax(a.Cfg.MaxBytesZminZmax)
}

// Plots are cached as a line of JSON with the headers, followed by the data.

func (a *API) getCached(cacheFileName string) (plot, bool) {
	if !a.Cfg.UseCache {
		return plot{}, false
	}
	contents, err := a.Cache.GetDataFromCache(cacheFileName, cache.OutputDir)
	if err != nil {
		return plot{}, false
	}
	headers, data, _ := bytes.Cut(contents, []byte("\n"))
	p := plot{data: data}
	if err := json.Unmarshal(headers, &p.headers); err != nil {
		log.Println("Ignoring a bad cache entry:", err)
		return plot{}, false
	}
	return p, true
}

// putCached stores a plot in the background. The client has its answer either
// way, so a failure is only worth a log line.
func (a *API) putCached(cacheFileName string, p plot) {
	if !a.Cfg.UseCache {
		return
	}
	a.cacheWrites.Go(func() {
		headers, err := json.Marshal(p.headers)
		if err == nil {
			err = a.Cache.PutItemInCache(cacheFileName, cache.OutputDir, slices.Concat(headers, []byte("\n"), p.data))
		}
		if err != nil {
			log.Println("Not caching a plot:", err)
		}
	})
}

func badRequest(c echo.Context, err error) error {
	return c.String(http.StatusBadRequest, err.Error())
}

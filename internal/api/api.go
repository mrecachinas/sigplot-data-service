package api

import (
	"net/http"
	"sync"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
)

type API struct {
	Cfg   *config.Config
	Cache *cache.Cache

	cacheWrites sync.WaitGroup
}

func NewSDSAPI(cfg *config.Config) *API {
	return &API{
		Cfg:   cfg,
		Cache: &cache.Cache{Location: cfg.CacheLocation},
	}
}

// Routes adds everything under /sds to e.
func (a *API) Routes(e *echo.Echo) {
	e.GET("/sds/fs", a.GetFileLocations)
	e.GET("/sds/fs/", a.GetFileLocations)
	for _, path := range []string{"/sds/fs/:location", "/sds/fs/:location/*"} {
		e.Match([]string{http.MethodGet, http.MethodHead}, path, a.GetFileOrDirectory)
	}
	e.GET("/sds/hdr/:location/*", a.GetBluefileHeader)

	e.GET("/sds/rdstile/:tileXsize/:tileYsize/:decXMode/:decYMode/:tileX/:tileY/:location/*", a.GetRDSTile)
	for _, cutType := range []string{"rds", "rdsxcut", "rdsycut"} {
		e.GET("/sds/"+cutType+"/:x1/:y1/:x2/:y2/:outxsize/:outysize/:location/*", a.GetRDSXYCut(cutType))
	}
	e.GET("/sds/lds/:x1/:x2/:outxsize/:outzsize/:location/*", a.GetLDS)

	// Anything else would fall through to the UI's page, with a 200.
	notFound := func(echo.Context) error { return echo.ErrNotFound }
	e.GET("/sds", notFound)
	e.GET("/sds/*", notFound)
}

// Wait returns once every response has been written to the cache.
func (a *API) Wait() {
	a.cacheWrites.Wait()
}

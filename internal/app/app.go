package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/labstack/echo-contrib/prometheus"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/spectriclabs/sigplot-data-service/internal/api"
	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
	"github.com/spectriclabs/sigplot-data-service/ui"
	"github.com/spf13/pflag"
)

func Run() {
	cfg := ParseCLI()
	cfg.LocationDetails = ParseSDSConfigFile(cfg.ConfigFile)

	if cfg.UseCache {
		SetupCache(
			cfg.CacheLocation,
			cfg.CachePollingInterval,
			cfg.CacheMaxBytes,
		)
	}

	// Setup API
	sdsapi := api.NewSDSAPI(&cfg)

	// Setup HTTP server
	e := SetupServer(sdsapi)

	// Run server until interrupted. Docker and Kubernetes stop containers with
	// SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	failed := make(chan error, 1)
	go func() {
		failed <- e.Start(fmt.Sprintf("%s:%d", cfg.Host, cfg.Port))
	}()
	select {
	case err := <-failed:
		log.Fatalln("Error running the server:", err)
	case <-ctx.Done():
		stop() // a second signal kills the server
	}

	// Let requests finish, for up to 10 seconds
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		log.Fatalln("Error shutting down:", err)
	}
	sdsapi.Wait()
}

func ParseCLI() config.Config {
	cfg := config.Config{}
	pflag.StringVarP(&cfg.Host, "host", "i", "0.0.0.0", "Host where the server will run")
	pflag.IntVarP(&cfg.Port, "port", "p", 5055, "Port where the server will run")
	pflag.BoolVarP(&cfg.Debug, "debug", "d", false, "Whether or not to enable debug logging")
	pflag.StringVarP(&cfg.ConfigFile, "config", "c", "./sds_config.json", "Location of SDS config file")
	pflag.BoolVarP(&cfg.UseCache, "use-cache", "u", true, "Use SDS Cache. Can be disabled for certain cases like testing.")
	pflag.StringVarP(&cfg.CacheLocation, "cache-location", "C", "./sdscache/", "Where the cache will be stored")
	pflag.IntVarP(&cfg.CachePollingInterval, "cache-polling-interval", "P", 60, "How often to check the cache (in seconds)")
	pflag.Int64VarP(&cfg.CacheMaxBytes, "cache-max-bytes", "m", 100000000, "How large to allow the cache to be")
	pflag.IntVarP(&cfg.MaxBytesZminZmax, "max-bytes-zmin-zmax", "z", 4000000, "How much of a file to read to find its zmin and zmax. Bigger files are sampled")
	pflag.Parse()

	return cfg
}

func SetupServer(api *api.API) *echo.Echo {
	e := echo.New()

	e.Debug = api.Cfg.Debug

	// Setup Middleware
	e.Use(middleware.CORS())
	e.Use(middleware.Logger())
	e.Use(middleware.Recover())

	api.Routes(e)

	// Setup SigPlot Data Service UI route
	indexData, err := ui.LoadUI()
	if err != nil {
		e.Logger.Fatal(err)
	}
	e.GET("/sigplot/ui/*", echo.WrapHandler(ui.FileServer()))
	e.GET("/*", func(c echo.Context) error {
		ui.SetIndexHeaders(c.Response())
		return c.HTMLBlob(http.StatusOK, indexData)
	})

	// Add Prometheus as middleware for metrics gathering
	p := prometheus.NewPrometheus("sigplot_data_service", nil)
	p.Use(e)

	return e
}

// SetupCache creates the cache's directories and starts keeping each of them
// below cacheMaxBytes.
func SetupCache(cacheLocation string, cachePollingInterval int, cacheMaxBytes int64) {
	for _, subDir := range []string{cache.OutputDir, cache.ObjectDir} {
		path := filepath.Join(cacheLocation, subDir)
		if err := os.MkdirAll(path, 0755); err != nil {
			log.Println("Error creating cache directory:", err)
			continue
		}
		go cache.CheckCache(path, cachePollingInterval, cacheMaxBytes)
	}
}

func ParseSDSConfigFile(cfgfile string) []config.Location {
	body, err := os.ReadFile(cfgfile)
	if err != nil {
		panic(err)
	}

	var cfg *config.Config
	err = json.Unmarshal(body, &cfg)
	if err != nil {
		panic(err)
	}

	return cfg.LocationDetails
}

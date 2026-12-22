package api

import (
	"sync"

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

// Wait returns once every response has been written to the cache.
func (a *API) Wait() {
	a.cacheWrites.Wait()
}

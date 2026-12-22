package api

import (
	"log"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
)

func (a *API) getCachedOutput(cacheFileName string) ([]byte, []byte, bool) {
	if !a.Cfg.UseCache {
		return nil, nil, false
	}

	data, err := a.Cache.GetDataFromCache(cacheFileName, cache.OutputDir)
	if err != nil {
		return nil, nil, false
	}
	meta, err := a.Cache.GetDataFromCache(cacheFileName+"meta", cache.OutputDir)
	if err != nil {
		return nil, nil, false
	}
	return data, meta, true
}

// putCachedOutput stores a response in the background. The client already has
// its answer, so failing to store it is only worth a log line.
func (a *API) putCachedOutput(cacheFileName string, data []byte, meta []byte) {
	if !a.Cfg.UseCache {
		return
	}
	a.cacheWrites.Go(func() {
		err := a.Cache.PutItemInCache(cacheFileName+"meta", cache.OutputDir, meta)
		if err == nil {
			err = a.Cache.PutItemInCache(cacheFileName, cache.OutputDir, data)
		}
		if err != nil {
			log.Println("Not caching a response:", err)
		}
	})
}

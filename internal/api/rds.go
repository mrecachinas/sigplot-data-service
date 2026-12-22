package api

import (
	"fmt"
	"slices"

	"github.com/labstack/echo/v4"
)

var tileSizes = []int{100, 200, 300, 400, 500}

// GetRDSTile handles retrieving tiles in a WMS-like
// tiling manner.
//
// The URL is of the form:
// /sds/rdstile/tileXSize/tileYSize/decXMode/decYMode/tileX/tileY/locationName
func (a *API) GetRDSTile(c echo.Context) error {
	r, err := bindRDSRequest(c)
	if err != nil {
		return badRequest(c, err)
	}
	if !slices.Contains(tileSizes, r.TileXSize) || !slices.Contains(tileSizes, r.TileYSize) {
		return badRequest(c, fmt.Errorf("tileXSize and tileYSize must be one of %v; given %d and %d", tileSizes, r.TileXSize, r.TileYSize))
	}
	if err := r.ComputeTileSizes(); err != nil {
		return badRequest(c, err)
	}

	return a.respond(c, r, func() ([]byte, error) {
		if err := r.SetRasterSize(); err != nil {
			return nil, err
		}
		if r.Xstart >= r.FileXSize || r.Ystart >= r.FileYSize {
			return nil, fmt.Errorf("invalid tile request: xstart=%d, filexsize=%d, ystart=%d, fileysize=%d", r.Xstart, r.FileXSize, r.Ystart, r.FileYSize)
		}
		// Tiles at the right and bottom edges can be cut short.
		r.Xsize = min(r.Xsize, r.FileXSize-r.Xstart)
		r.Ysize = min(r.Ysize, r.FileYSize-r.Ystart)
		r.Outxsize = r.Xsize / r.DecX
		r.Outysize = r.Ysize / r.DecY
		return a.drawRaster(r)
	})
}

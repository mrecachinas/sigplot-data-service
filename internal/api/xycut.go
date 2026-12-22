package api

import (
	"fmt"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

// GetRDSXYCut returns the handler for part of a raster ("rds"), or for a line
// through it along x ("rdsxcut") or y ("rdsycut").
//
// The URL is of the form:
// /sds/cutType/x1/y1/x2/y2/outxsize/outysize/locationName
func (a *API) GetRDSXYCut(cutType string) echo.HandlerFunc {
	return func(c echo.Context) error {
		r, err := bindRDSRequest(c)
		if err != nil {
			return badRequest(c, err)
		}
		if min(r.X1, r.X2, r.Y1, r.Y2) < 0 {
			return badRequest(c, fmt.Errorf("coordinates must be >= 0: x1=%d, y1=%d, x2=%d, y2=%d", r.X1, r.Y1, r.X2, r.Y2))
		}
		if err := sds.ValidateOutputSize("outxsize", r.Outxsize); err != nil {
			return badRequest(c, err)
		}
		if err := sds.ValidateOutputSize("outysize", r.Outysize); err != nil {
			return badRequest(c, err)
		}
		r.ComputeRequestSizes()
		if r.Xsize < 1 || r.Ysize < 1 {
			return badRequest(c, fmt.Errorf("bad Xsize or ysize. xsize: %d ysize: %d", r.Xsize, r.Ysize))
		}
		if cutType == "rdsxcut" && r.Ysize > 1 {
			return badRequest(c, fmt.Errorf("currently only support cut of one y line. ysize: %d", r.Ysize))
		}
		if cutType == "rdsycut" && r.Xsize > 1 {
			return badRequest(c, fmt.Errorf("currently only support cut of one x line. xsize: %d", r.Xsize))
		}

		return a.respond(c, r, func() ([]byte, error) {
			if err := r.SetRasterSize(); err != nil {
				return nil, err
			}
			if r.Xstart+r.Xsize > r.FileXSize || r.Ystart+r.Ysize > r.FileYSize {
				return nil, fmt.Errorf("requested up to x=%d, y=%d but the file is %d by %d", r.Xstart+r.Xsize, r.Ystart+r.Ysize, r.FileXSize, r.FileYSize)
			}
			if cutType == "rds" {
				return a.drawRaster(r)
			}
			// For a line, the last size in the URL is the plot's height.
			r.Outzsize = r.Outysize
			return a.drawLine(r, cutType)
		})
	}
}

package api

import (
	"fmt"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

// GetLDS handles line plots of type 1000 files.
//
// The URL is of the form:
// /sds/lds/x1/x2/outxsize/outzsize/locationName
func (a *API) GetLDS(c echo.Context) error {
	r, err := bindRDSRequest(c)
	if err != nil {
		return badRequest(c, err)
	}
	if min(r.X1, r.X2) < 0 {
		return badRequest(c, fmt.Errorf("x1 %d and x2 %d must be >= 0", r.X1, r.X2))
	}
	if err := sds.ValidateOutputSize("outxsize", r.Outxsize); err != nil {
		return badRequest(c, err)
	}
	if err := sds.ValidateOutputSize("outzsize", r.Outzsize); err != nil {
		return badRequest(c, err)
	}
	r.ComputeRequestSizes()
	r.Ysize = 1
	if r.Xsize < 1 {
		return badRequest(c, fmt.Errorf("bad xsize: %d", r.Xsize))
	}

	return a.respond(c, r, func() ([]byte, error) {
		if err := r.SetLineSize(); err != nil {
			return nil, err
		}
		if r.Xstart+r.Xsize > r.FileXSize {
			return nil, fmt.Errorf("requested up to x=%d but the file has %d samples", r.Xstart+r.Xsize, r.FileXSize)
		}
		return a.drawLine(r, "lds")
	})
}

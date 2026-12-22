package api

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

// pathParam returns a decoded part of the URL's path. Echo leaves parameters
// encoded when the path has escapes that aren't strictly needed, such as the
// %3A that browsers send for a colon in a file name.
func pathParam(c echo.Context, name string) (string, error) {
	value := c.Param(name)
	if c.Request().URL.RawPath == "" {
		return value, nil
	}
	return url.PathUnescape(value)
}

// bindRDSRequest reads everything a plot request can have in its URL. Which of
// the path parameters are there depends on the route.
func bindRDSRequest(c echo.Context) (*sds.RdsRequest, error) {
	fileName, err := pathParam(c, "*")
	if err != nil {
		return nil, err
	}
	r := &sds.RdsRequest{FileName: fileName}
	err = echo.PathParamsBinder(c).
		Int("tileXsize", &r.TileXSize).
		Int("tileYsize", &r.TileYSize).
		Int("decXMode", &r.DecXMode).
		Int("decYMode", &r.DecYMode).
		Int("tileX", &r.TileX).
		Int("tileY", &r.TileY).
		Int("outxsize", &r.Outxsize).
		Int("outysize", &r.Outysize).
		Int("outzsize", &r.Outzsize).
		Int("x1", &r.X1).
		Int("x2", &r.X2).
		Int("y1", &r.Y1).
		Int("y2", &r.Y2).
		BindError()
	if err != nil {
		return nil, readable(err)
	}
	err = echo.QueryParamsBinder(c).
		Int("subsize", &r.Subsize).
		Float64("zmin", &r.Zmin).
		Float64("zmax", &r.Zmax).
		String("transform", &r.Transform).
		String("colormap", &r.ColorMap).
		String("cxmode", &r.Cxmode).
		String("outfmt", &r.OutputFmt).
		BindError()
	if err != nil {
		return nil, readable(err)
	}
	for _, z := range []float64{r.Zmin, r.Zmax} {
		if math.IsNaN(z) || math.IsInf(z, 0) {
			return nil, fmt.Errorf("zmin and zmax must be finite; given %g", z)
		}
	}
	r.Zset = c.QueryParam("zmin") != "" && c.QueryParam("zmax") != ""
	r.ApplyBindDefaults()
	return r, nil
}

// readable says which parameter was wrong, without echo's internals.
func readable(err error) error {
	var bindingErr *echo.BindingError
	if errors.As(err, &bindingErr) {
		return fmt.Errorf("invalid %s: %q", bindingErr.Field, strings.Join(bindingErr.Values, ","))
	}
	return err
}

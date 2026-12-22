package api

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/minio/minio-go/v7"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
	"github.com/spectriclabs/sigplot-data-service/internal/sds"
)

// safeFileLocation leaves out paths and credentials.
type safeFileLocation struct {
	LocationName string `json:"location_name"`
	LocationType string `json:"location_type"`
}

func (a *API) GetBluefileHeader(c echo.Context) error {
	locationName, filePath, err := fileParams(c)
	if err != nil {
		return badRequest(c, err)
	}
	if !sds.IsBlueFile(filePath) {
		return badRequest(c, errors.New("can only return headers for bluefiles (.tmp or .prm)"))
	}
	source, err := sds.FindSource(c.Request().Context(), a.Cfg, a.Cache, locationName, filePath)
	if err != nil {
		return badRequest(c, err)
	}
	file, err := source.Open()
	if err != nil {
		return badRequest(c, err)
	}
	defer func() { _ = file.Close() }()

	var bluefileheader bluefile.BlueHeader
	if err := binary.Read(file, binary.LittleEndian, &bluefileheader); err != nil {
		return badRequest(c, fmt.Errorf("failed to read the file header: %w", err))
	}

	blueShort := bluefile.BlueHeaderShortenedFields{
		Version:   string(bluefileheader.Version[:]),
		HeadRep:   string(bluefileheader.HeadRep[:]),
		DataRep:   string(bluefileheader.DataRep[:]),
		Detached:  bluefileheader.Detached,
		Protected: bluefileheader.Protected,
		Pipe:      bluefileheader.Pipe,
		ExtStart:  bluefileheader.ExtStart,
		DataStart: bluefileheader.DataStart,
		DataSize:  bluefileheader.DataSize,
		FileType:  bluefileheader.FileType,
		Format:    string(bluefileheader.Format[:]),
		Flagmask:  bluefileheader.Flagmask,
		Timecode:  bluefileheader.Timecode,
		Xstart:    bluefileheader.Xstart,
		Xdelta:    bluefileheader.Xdelta,
		Xunits:    bluefileheader.Xunits,
		Subsize:   bluefileheader.Subsize,
		Ystart:    bluefileheader.Ystart,
		Ydelta:    bluefileheader.Ydelta,
		Yunits:    bluefileheader.Yunits,
	}

	blueShort.Spa = bluefile.SPA[string(blueShort.Format[0])]
	blueShort.Bps = bluefile.BPS[string(blueShort.Format[1])]
	blueShort.Bpa = float64(blueShort.Spa) * blueShort.Bps
	if blueShort.FileType == 1000 {
		blueShort.Ape = 1
	} else {
		blueShort.Ape = int(blueShort.Subsize)
	}

	blueShort.Bpe = float64(blueShort.Ape) * blueShort.Bpa
	blueShort.Size = int(blueShort.DataSize / (blueShort.Bpa * float64(blueShort.Ape)))

	return c.JSON(http.StatusOK, blueShort)
}

func fileParams(c echo.Context) (locationName, filePath string, err error) {
	if locationName, err = pathParam(c, "location"); err != nil {
		return "", "", err
	}
	filePath, err = pathParam(c, "*")
	return locationName, filePath, err
}

func (a *API) GetFileLocations(c echo.Context) error {
	locations := make([]safeFileLocation, 0, len(a.Cfg.LocationDetails))
	for _, location := range a.Cfg.LocationDetails {
		locations = append(locations, safeFileLocation{
			LocationName: location.LocationName,
			LocationType: location.LocationType,
		})
	}
	return c.JSON(200, locations)
}

// GetFileOrDirectory returns a file's contents, or lists a directory.
func (a *API) GetFileOrDirectory(c echo.Context) error {
	locationName, filePath, err := fileParams(c)
	if err != nil {
		return badRequest(c, err)
	}
	location, ok := a.Cfg.FindLocation(locationName)
	if !ok {
		return badRequest(c, fmt.Errorf("couldn't find location %s", locationName))
	}
	switch location.LocationType {
	case "localFile":
		return getLocal(c, location, filePath)
	case "minio":
		return getMinio(c, location, filePath)
	default:
		return badRequest(c, fmt.Errorf("listing files not supported for location type: %s", location.LocationType))
	}
}

func getLocal(c echo.Context, location config.Location, filePath string) error {
	fullPath, err := sds.ResolvePath(location.Path, filePath)
	if err != nil {
		return badRequest(c, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		c.Logger().Error(err)
		return badRequest(c, fmt.Errorf("error reading path %s", filePath))
	}
	if info.Mode().IsRegular() {
		file, err := os.Open(fullPath)
		if err != nil {
			c.Logger().Error(err)
			return badRequest(c, fmt.Errorf("error reading path %s", filePath))
		}
		defer func() { _ = file.Close() }()
		return serveFile(c, filePath, sds.FileVersion(info), info.ModTime(), file)
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		c.Logger().Error(err)
		return badRequest(c, fmt.Errorf("error reading path %s", filePath))
	}
	files := make([]sds.File, 0, len(entries))
	for _, entry := range entries {
		file := sds.File{Filename: entry.Name(), Type: "file"}
		if entry.IsDir() {
			file.Type = "directory"
		}
		files = append(files, file)
	}
	return c.JSON(http.StatusOK, files)
}

func getMinio(c echo.Context, location config.Location, filePath string) error {
	ctx := c.Request().Context()

	// A path without a trailing slash could be an object or a directory.
	var objectErr error
	if filePath != "" && !strings.HasSuffix(filePath, "/") {
		object, info, err := sds.OpenObject(ctx, location, filePath)
		if err == nil {
			defer func() { _ = object.Close() }()
			return serveFile(c, filePath, info.ETag, info.LastModified, object)
		}
		objectErr = err
	}

	files, err := sds.ListObjects(ctx, location, filePath)
	if errors.Is(err, fs.ErrNotExist) && objectErr != nil {
		err = objectErr // it's not a directory either, so this says more
	}
	if err != nil {
		c.Logger().Error(err)
		return c.String(minioStatus(err), err.Error())
	}
	return c.JSON(http.StatusOK, files)
}

func minioStatus(err error) int {
	if sds.IsInvalidPath(err) {
		return http.StatusBadRequest
	}
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusNotFound
	}
	switch minio.ToErrorResponse(err).Code {
	case "NoSuchKey", "NoSuchBucket":
		return http.StatusNotFound
	case "AccessDenied":
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// serveFile sends a file's contents. ServeContent also answers HEAD and range
// requests, and spares clients that already have this version.
func serveFile(c echo.Context, filePath, version string, modified time.Time, contents io.ReadSeeker) error {
	header := c.Response().Header()
	header.Set(echo.HeaderContentType, sds.ContentTypeForPath(filePath))
	header.Set(echo.HeaderCacheControl, "no-cache") // reuse it, but ask first
	header.Set("ETag", strconv.Quote(version))
	http.ServeContent(c.Response(), c.Request(), filePath, modified, contents)
	return nil
}

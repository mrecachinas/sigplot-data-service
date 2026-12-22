package sds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
)

// DataFile is an open data file.
type DataFile interface {
	io.ReadSeekCloser
	io.ReaderAt
}

// Source is a data file in a configured location.
type Source struct {
	// ID identifies the file and changes when its contents do, so that anything
	// worked out from them can be cached under it.
	ID   string
	Open func() (DataFile, error)
}

// FindSource looks up a data file without reading it.
func FindSource(ctx context.Context, cfg *config.Config, sdsCache *cache.Cache, locationName string, filePath string) (*Source, error) {
	location, ok := cfg.FindLocation(locationName)
	if !ok {
		return nil, fmt.Errorf("couldn't find location %s", locationName)
	}
	id := func(version string) string {
		return strings.Join([]string{locationName, filePath, version}, "\x00")
	}

	switch location.LocationType {
	case "localFile":
		fullPath, err := ResolvePath(location.Path, filePath)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(fullPath)
		if err != nil {
			return nil, withoutServerPath(filePath, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file", filePath)
		}
		return &Source{ID: id(FileVersion(info)), Open: func() (DataFile, error) {
			file, err := os.Open(fullPath)
			if err != nil {
				return nil, withoutServerPath(filePath, err)
			}
			return file, nil
		}}, nil

	case "minio":
		object, err := findObject(ctx, location, filePath)
		if err != nil {
			return nil, err
		}
		return &Source{ID: id(object.info.ETag), Open: func() (DataFile, error) {
			return object.open(ctx, cfg, sdsCache)
		}}, nil

	default:
		return nil, fmt.Errorf("unsupported location type %s in %s", location.LocationType, location.LocationName)
	}
}

// FileVersion returns a string that changes when a local file does.
func FileVersion(info fs.FileInfo) string {
	return fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())
}

// withoutServerPath keeps the location's real path out of errors sent to
// clients.
func withoutServerPath(filePath string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("%s: %w", filePath, err)
}

// memoryFile is a DataFile that has been read into memory.
type memoryFile struct{ *bytes.Reader }

func (memoryFile) Close() error { return nil }

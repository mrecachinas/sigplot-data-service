package sds

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var ErrInvalidPath = errors.New("invalid path")

func IsInvalidPath(err error) bool {
	return errors.Is(err, ErrInvalidPath)
}

func ResolvePath(base, userPath string) (string, error) {
	if strings.ContainsRune(userPath, '\x00') {
		return "", ErrInvalidPath
	}
	normalizedPath := strings.ReplaceAll(userPath, "\\", "/")
	normalizedUserPath := filepath.FromSlash(normalizedPath)
	if filepath.IsAbs(normalizedUserPath) || hasParentSegment(normalizedPath) {
		return "", fmt.Errorf("%w: path escapes location", ErrInvalidPath)
	}

	basePath := filepath.Clean(base)
	if !filepath.IsAbs(basePath) {
		var err error
		basePath, err = filepath.Abs(basePath)
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(basePath, normalizedUserPath), nil
}

func ResolveObjectKey(base, userPath string) (string, error) {
	if strings.ContainsRune(userPath, '\x00') {
		return "", ErrInvalidPath
	}
	normalizedUserPath := strings.ReplaceAll(userPath, "\\", "/")
	if path.IsAbs(normalizedUserPath) || hasParentSegment(normalizedUserPath) {
		return "", fmt.Errorf("%w: path escapes location", ErrInvalidPath)
	}
	normalizedBase := strings.ReplaceAll(base, "\\", "/")
	if hasParentSegment(normalizedBase) {
		return "", fmt.Errorf("%w: base path escapes location", ErrInvalidPath)
	}

	fullPath := path.Clean(path.Join(normalizedBase, normalizedUserPath))
	if fullPath == "." {
		return "", nil
	}
	return fullPath, nil
}

func ObjectListPrefix(base, userPath string) (string, error) {
	prefix, err := ResolveObjectKey(base, userPath)
	if err != nil || prefix == "" || strings.HasSuffix(prefix, "/") {
		return prefix, err
	}
	return prefix + "/", nil
}

// IsBlueFile says whether a file is a BLUE file, going by its name.
func IsBlueFile(filePath string) bool {
	return strings.Contains(filePath, ".tmp") || strings.Contains(filePath, ".prm")
}

func ContentTypeForPath(filePath string) string {
	if IsBlueFile(filePath) {
		return "application/bluefile"
	}
	return "application/binary"
}

func hasParentSegment(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

// Package cache keeps rendered responses and copies of MinIO objects on disk.
package cache

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Subdirectories of the cache.
const (
	OutputDir = "outputFiles"
	ObjectDir = "miniocache"
)

const memoryLimit = 100 * 1024 * 1024

// Cache stores files in subdirectories of Location. Names come from FileName,
// so the contents behind a name never change.
type Cache struct {
	Location string
	memory   memoryCache
}

// FileName returns the name to cache something under, given everything that
// identifies it. It hashes the parts so that no two things can share a name,
// and so that long URLs still make a valid file name.
func FileName(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		// The length keeps ("ab", "c") apart from ("a", "bc").
		_, _ = fmt.Fprintf(hash, "%d:%s", len(part), part)
	}
	return "sds_" + hex.EncodeToString(hash.Sum(nil))
}

// GetDataFromCache returns the data stored by PutItemInCache. The slice belongs
// to the cache and must not be changed.
func (c *Cache) GetDataFromCache(cacheFileName string, subDir string) ([]byte, error) {
	key := memoryKey{subDir, cacheFileName}
	if data, ok := c.memory.get(key); ok {
		return data, nil
	}
	data, err := os.ReadFile(filepath.Join(c.Location, subDir, cacheFileName))
	if err != nil {
		return nil, err
	}
	c.memory.set(key, data)
	return data, nil
}

// PutItemInCache stores data on disk and keeps a copy in memory.
func (c *Cache) PutItemInCache(cacheFileName string, subDir string, data []byte) error {
	if err := c.PutFileInCache(cacheFileName, subDir, bytes.NewReader(data), int64(len(data))); err != nil {
		return err
	}
	c.memory.set(memoryKey{subDir, cacheFileName}, data)
	return nil
}

// GetFileFromCache opens a file stored by PutFileInCache.
func (c *Cache) GetFileFromCache(cacheFileName string, subDir string) (*os.File, error) {
	return os.Open(filepath.Join(c.Location, subDir, cacheFileName))
}

// PutFileInCache stores size bytes from r on disk only. The file appears once
// it is complete.
func (c *Cache) PutFileInCache(cacheFileName string, subDir string, r io.Reader, size int64) (err error) {
	dir := filepath.Join(c.Location, subDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, cacheFileName+tempMarker+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()

	written, err := io.Copy(file, r)
	if err == nil && written != size {
		err = fmt.Errorf("got %d bytes, expected %d", written, size)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, cacheFileName))
}

// memoryCache holds the most recently used data, up to memoryLimit bytes.
type memoryCache struct {
	mu      sync.Mutex
	entries map[memoryKey]*list.Element
	recent  list.List // of memoryEntry, latest first
	size    int
}

type memoryKey struct {
	subDir string
	name   string
}

type memoryEntry struct {
	key  memoryKey
	data []byte
}

func (m *memoryCache) get(key memoryKey) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	element, ok := m.entries[key]
	if !ok {
		return nil, false
	}
	m.recent.MoveToFront(element)
	return element.Value.(memoryEntry).data, true
}

func (m *memoryCache) set(key memoryKey, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.entries[key]; ok || len(data) > memoryLimit {
		return
	}
	if m.entries == nil {
		m.entries = make(map[memoryKey]*list.Element)
	}
	m.entries[key] = m.recent.PushFront(memoryEntry{key, data})
	m.size += len(data)
	for m.size > memoryLimit {
		oldest := m.recent.Remove(m.recent.Back()).(memoryEntry)
		delete(m.entries, oldest.key)
		m.size -= len(oldest.data)
	}
}

// tempMarker is in the name of files that are still being written.
const tempMarker = ".tmp."

// CheckCache removes the oldest files in cachePath whenever they add up to more
// than maxBytes. It checks every checkInterval seconds and never returns.
func CheckCache(cachePath string, checkInterval int, maxBytes int64) {
	ticker := time.NewTicker(time.Duration(max(checkInterval, 1)) * time.Second)
	for ; ; <-ticker.C {
		if err := checkCacheOnce(cachePath, maxBytes); err != nil {
			log.Println("CheckCache Error: ", err)
		}
	}
}

func checkCacheOnce(cachePath string, maxBytes int64) error {
	entries, err := os.ReadDir(cachePath)
	if err != nil {
		return err
	}
	var files []fs.FileInfo
	var currentBytes int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !strings.HasPrefix(info.Name(), "sds") {
			continue
		}
		// Leave files that are being written, but not ones left by a crash.
		if strings.Contains(info.Name(), tempMarker) && time.Since(info.ModTime()) < time.Hour {
			continue
		}
		files = append(files, info)
		currentBytes += info.Size()
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })

	var errs []error
	for _, file := range files {
		if currentBytes <= maxBytes {
			break
		}
		log.Println("Cache over Maximum. Removing Old File", file.Name())
		if err := os.Remove(filepath.Join(cachePath, file.Name())); err != nil {
			errs = append(errs, err)
			continue
		}
		currentBytes -= file.Size()
	}
	return errors.Join(errs...)
}

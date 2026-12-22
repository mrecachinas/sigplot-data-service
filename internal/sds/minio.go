package sds

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.org/x/sync/singleflight"

	"github.com/spectriclabs/sigplot-data-service/internal/cache"
	"github.com/spectriclabs/sigplot-data-service/internal/config"
)

const (
	// objectInfoTTL is how long to assume an object hasn't changed. A plot can
	// be dozens of tiles, and checking takes a round trip.
	objectInfoTTL  = 5 * time.Second
	maxObjectInfos = 1 << 12 // objects remembered before starting over
)

var (
	minioClients sync.Map // of config.Location to *minio.Client
	downloads    singleflight.Group

	objectInfos = struct {
		sync.Mutex
		known map[objectID]checkedInfo
	}{known: make(map[objectID]checkedInfo)}
)

type objectID struct {
	endpoint string
	bucket   string
	key      string
}

type checkedInfo struct {
	minio.ObjectInfo
	at time.Time
}

type object struct {
	objectID
	client *minio.Client
	info   minio.ObjectInfo
}

func minioClient(location config.Location) (*minio.Client, error) {
	if client, ok := minioClients.Load(location); ok {
		return client.(*minio.Client), nil
	}
	client, err := minio.New(location.Location, &minio.Options{
		Creds:  credentials.NewStaticV4(location.MinioAccessKey, location.MinioSecretKey, ""),
		Secure: location.MinioUseSSL,
	})
	if err != nil {
		return nil, err
	}
	actual, _ := minioClients.LoadOrStore(location, client)
	return actual.(*minio.Client), nil
}

// findObject looks up an object's current version.
func findObject(ctx context.Context, location config.Location, filePath string) (*object, error) {
	client, err := minioClient(location)
	if err != nil {
		return nil, err
	}
	key, err := ResolveObjectKey(location.Path, filePath)
	if err != nil {
		return nil, err
	}
	id := objectID{location.Location, location.MinioBucket, key}

	objectInfos.Lock()
	known, ok := objectInfos.known[id]
	objectInfos.Unlock()
	if ok && time.Since(known.at) < objectInfoTTL {
		return &object{id, client, known.ObjectInfo}, nil
	}

	info, err := client.StatObject(ctx, id.bucket, id.key, minio.StatObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filePath, err)
	}
	objectInfos.Lock()
	defer objectInfos.Unlock()
	if len(objectInfos.known) >= maxObjectInfos {
		clear(objectInfos.known)
	}
	objectInfos.known[id] = checkedInfo{info, time.Now()}
	return &object{id, client, info}, nil
}

// open returns the object's contents, from a copy on disk if caching is on.
func (o *object) open(ctx context.Context, cfg *config.Config, sdsCache *cache.Cache) (DataFile, error) {
	if cfg.UseCache {
		file, err := o.openCached(ctx, sdsCache)
		if err == nil {
			return file, nil
		}
		log.Printf("Reading %s without the cache: %v", o.key, err)
	}

	data := bytes.NewBuffer(make([]byte, 0, o.info.Size))
	err := o.download(ctx, func(contents io.Reader) error {
		_, err := io.Copy(data, contents)
		return err
	})
	if err != nil {
		return nil, err
	}
	return memoryFile{bytes.NewReader(data.Bytes())}, nil
}

func (o *object) openCached(ctx context.Context, sdsCache *cache.Cache) (DataFile, error) {
	name := cache.FileName(o.endpoint, o.bucket, o.key, o.info.ETag)
	if file, err := sdsCache.GetFileFromCache(name, cache.ObjectDir); err == nil {
		return file, nil
	}
	_, err, _ := downloads.Do(name, func() (any, error) {
		// Other requests may be waiting for this download too, so carry on even
		// if the one that started it goes away.
		return nil, o.download(context.WithoutCancel(ctx), func(contents io.Reader) error {
			return sdsCache.PutFileInCache(name, cache.ObjectDir, contents, o.info.Size)
		})
	})
	if err != nil {
		return nil, err
	}
	return sdsCache.GetFileFromCache(name, cache.ObjectDir)
}

// download passes the object's contents to save. It fails if the object is no
// longer the version that was looked up.
func (o *object) download(ctx context.Context, save func(io.Reader) error) error {
	var options minio.GetObjectOptions
	if err := options.SetMatchETag(o.info.ETag); err != nil {
		return err
	}
	contents, err := o.client.GetObject(ctx, o.bucket, o.key, options)
	if err != nil {
		return err
	}
	defer closeQuietly(contents)
	if err := save(contents); err != nil {
		// Look the object up again next time, in case it has changed.
		objectInfos.Lock()
		delete(objectInfos.known, o.objectID)
		objectInfos.Unlock()
		return err
	}
	return nil
}

// OpenObject opens an object to stream it straight from MinIO.
func OpenObject(ctx context.Context, location config.Location, filePath string) (*minio.Object, minio.ObjectInfo, error) {
	client, err := minioClient(location)
	if err != nil {
		return nil, minio.ObjectInfo{}, err
	}
	key, err := ResolveObjectKey(location.Path, filePath)
	if err != nil {
		return nil, minio.ObjectInfo{}, err
	}
	contents, err := client.GetObject(ctx, location.MinioBucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, minio.ObjectInfo{}, err
	}
	info, err := contents.Stat()
	if err != nil {
		closeQuietly(contents)
		return nil, minio.ObjectInfo{}, err
	}
	return contents, info, nil
}

// ListObjects lists what is directly inside a directory. MinIO only has
// directories in the sense that keys contain slashes, so one that nothing is
// in doesn't exist.
func ListObjects(ctx context.Context, location config.Location, dirPath string) ([]File, error) {
	client, err := minioClient(location)
	if err != nil {
		return nil, err
	}
	prefix, err := ObjectListPrefix(location.Path, dirPath)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // stops the listing if we return early

	files := []File{}
	exists := dirPath == ""
	for info := range client.ListObjects(ctx, location.MinioBucket, minio.ListObjectsOptions{Prefix: prefix}) {
		if info.Err != nil {
			return nil, info.Err
		}
		exists = true
		if info.Key == prefix {
			continue // a marker for the directory itself
		}
		file := File{Filename: path.Base(info.Key), Type: "file"}
		if strings.HasSuffix(info.Key, "/") {
			file.Type = "directory"
		}
		files = append(files, file)
	}
	if !exists {
		return nil, fmt.Errorf("%s: %w", dirPath, fs.ErrNotExist)
	}
	return files, nil
}

// closeQuietly closes something that was only read from, where failing to
// close it can't lose anything.
func closeQuietly(c io.Closer) { _ = c.Close() }

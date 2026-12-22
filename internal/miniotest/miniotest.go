// Package miniotest has a stand-in for a MinIO server, for tests.
package miniotest

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spectriclabs/sigplot-data-service/internal/config"
)

// Server serves objects from memory. Object names include their bucket.
type Server struct {
	Delay time.Duration // before each download

	http      *httptest.Server
	mu        sync.Mutex
	objects   map[string]string
	denied    map[string]bool
	downloads int
}

func New(t testing.TB, objects map[string]string) *Server {
	s := &Server{objects: objects, denied: make(map[string]bool)}
	s.http = httptest.NewServer(s)
	t.Cleanup(s.http.Close)
	return s
}

// Location is a configured location for one of the server's buckets.
func (s *Server) Location(name, bucket string) config.Location {
	return config.Location{
		LocationName:   name,
		LocationType:   "minio",
		Location:       s.http.Listener.Addr().String(),
		MinioBucket:    bucket,
		MinioAccessKey: "access",
		MinioSecretKey: "secret",
	}
}

func (s *Server) Put(name, contents string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[name] = contents
}

// Deny makes the server refuse to serve an object.
func (s *Server) Deny(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.denied[name] = true
}

// Downloads is how many times an object has been downloaded.
func (s *Server) Downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloads
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	query := r.URL.Query()
	s.mu.Lock()
	contents, exists := s.objects[name]
	denied := s.denied[name]
	if r.Method == http.MethodGet && exists && !denied {
		s.downloads++
	}
	s.mu.Unlock()

	switch {
	case query.Has("location"):
		_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`)
	case query.Has("list-type"):
		s.list(w, strings.TrimSuffix(name, "/")+"/", query.Get("prefix"))
	case denied:
		fail(w, http.StatusForbidden, "AccessDenied")
	case !exists:
		fail(w, http.StatusNotFound, "NoSuchKey")
	default:
		if r.Method == http.MethodGet {
			time.Sleep(s.Delay)
		}
		sum := md5.Sum([]byte(contents))
		w.Header().Set("ETag", strconv.Quote(hex.EncodeToString(sum[:])))
		http.ServeContent(w, r, "", time.Unix(1e9, 0), strings.NewReader(contents))
	}
}

func (s *Server) list(w http.ResponseWriter, bucket, prefix string) {
	type contents struct{ Key string }
	type commonPrefix struct{ Prefix string }
	result := struct {
		XMLName        xml.Name `xml:"ListBucketResult"`
		Contents       []contents
		CommonPrefixes []commonPrefix
	}{}
	directories := make(map[string]bool)
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.objects {
		rest, ok := strings.CutPrefix(name, bucket+prefix)
		if !ok {
			continue
		}
		if directory, _, ok := strings.Cut(rest, "/"); ok {
			if key := prefix + directory + "/"; !directories[key] {
				directories[key] = true
				result.CommonPrefixes = append(result.CommonPrefixes, commonPrefix{key})
			}
			continue
		}
		result.Contents = append(result.Contents, contents{prefix + rest})
	}
	_ = xml.NewEncoder(w).Encode(result)
}

func fail(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "<Error><Code>"+code+"</Code></Error>")
}

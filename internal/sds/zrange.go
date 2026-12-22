package sds

import (
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	scanBlock   = 1 << 16 // samples each worker holds at once
	minRun      = 1 << 12 // samples; avoids one read per row in narrow files
	maxRuns     = 1 << 11
	partialRuns = 64
	maxRanges   = 1 << 12 // ranges remembered before starting over
)

type Zminzmax struct {
	Zmin float64
	Zmax float64
}

var zranges = struct {
	sync.Mutex
	scans singleflight.Group
	found map[string]Zminzmax
}{found: make(map[string]Zminzmax)}

// FindZminMax sets Zmin and Zmax from the file's data, so that every view of a
// file is coloured the same way. It reads about maxBytes at most and samples
// anything bigger.
func (request *RdsRequest) FindZminMax(maxBytes int) error {
	key := fmt.Sprintf("%s\x00%s\x00%d", request.Source, request.Cxmode, request.FileXSize)
	found, err, _ := zranges.scans.Do(key, func() (any, error) {
		zranges.Lock()
		z, ok := zranges.found[key]
		zranges.Unlock()
		if ok {
			return z, nil
		}

		start := time.Now()
		z, err := request.scanRange(maxBytes)
		if err != nil {
			return z, err
		}
		log.Printf("%s: found zmin %g and zmax %g in %s", request.FileName, z.Zmin, z.Zmax, time.Since(start))

		zranges.Lock()
		defer zranges.Unlock()
		if len(zranges.found) >= maxRanges {
			clear(zranges.found)
		}
		zranges.found[key] = z
		return z, nil
	})
	z := found.(Zminzmax)
	request.Zmin, request.Zmax = z.Zmin, z.Zmax
	return err
}

// scanRange finds the lowest and highest values in the sampled runs. It ignores
// NaN and infinities, which would leave no usable scale for everything else.
func (request *RdsRequest) scanRange(maxBytes int) (Zminzmax, error) {
	starts, length := request.sampleRuns(maxBytes)
	total := request.FileXSize * request.FileYSize
	found := make([]Zminzmax, len(starts))
	err := parallel(len(starts), func() func(int) error {
		reader := sampleReader{request: request}
		return func(i int) error {
			lo, hi := math.Inf(1), math.Inf(-1)
			end := min(starts[i]+length, total)
			for first := starts[i]; first < end; first += scanBlock {
				values, valid, err := reader.read(first, min(scanBlock, end-first))
				if err != nil {
					return err
				}
				for _, v := range values[:valid] {
					if v < lo && v >= -math.MaxFloat64 {
						lo = v
					}
					if v > hi && v <= math.MaxFloat64 {
						hi = v
					}
				}
			}
			found[i] = Zminzmax{lo, hi}
			return nil
		}
	})
	if err != nil {
		return Zminzmax{}, err
	}

	z := Zminzmax{math.Inf(1), math.Inf(-1)}
	for _, f := range found {
		z.Zmin = min(z.Zmin, f.Zmin)
		z.Zmax = max(z.Zmax, f.Zmax)
	}
	if z.Zmin > z.Zmax {
		return Zminzmax{}, nil // nothing finite
	}
	return z, nil
}

// sampleRuns picks which runs of samples to scan, as where each starts and
// their length. A file within maxBytes is covered completely. A bigger one is
// sampled in whole rows, spread evenly from the first to the last so that a
// feature in any column is seen. If even two rows would be too much, as in a
// long 1-D file, it is sampled in shorter runs.
func (request *RdsRequest) sampleRuns(maxBytes int) (starts []int, length int) {
	columns, rows := request.FileXSize, request.FileYSize
	total := columns * rows
	budget := max(maxBytes/request.bitsPerSample()*8, 2*minRun)

	run := max(minRun, budget/maxRuns)
	rowsPerRun := (run + columns - 1) / columns
	length = rowsPerRun * columns
	if total <= budget {
		for start := 0; start < total; start += length {
			starts = append(starts, start)
		}
		return starts, length
	}

	if count := budget / length; count >= 2 {
		for i := range count {
			starts = append(starts, (rows-rowsPerRun)*i/(count-1)*columns)
		}
		return starts, length
	}

	length = budget / partialRuns
	for i := range partialRuns {
		starts = append(starts, (total-length)*i/(partialRuns-1))
	}
	return starts, length
}

package sds

import (
	"bytes"
	"encoding/binary"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

// floatRaster is a request for an SF file with the given values.
func floatRaster(t testing.TB, columns, rows int, value func(column, row int) float32) RdsRequest {
	t.Helper()
	data := make([]float32, columns*rows)
	for i := range data {
		data[i] = value(i%columns, i/columns)
	}
	contents, err := binary.Append(nil, binary.LittleEndian, data)
	if err != nil {
		t.Fatal(err)
	}
	return RdsRequest{Source: t.Name(), Reader: bytes.NewReader(contents), FileFormat: "SF", Cxmode: "Re", FileXSize: columns, FileYSize: rows}
}

func TestSampleRunsCoverTheFile(t *testing.T) {
	const maxBytes = 1000000 // 250,000 SF samples
	for _, size := range [][2]int{
		{1, 1}, {1, 200000}, {3, 70000}, {1000, 200}, {250000, 1}, // read completely
		{1000, 251}, {1000, 500}, {1000, 900}, {1000, 100000}, {7, 1000000}, {100000, 30}, {300000, 2}, {1 << 30, 1}, {1 << 24, 1 << 20},
	} {
		columns, rows := size[0], size[1]
		r := RdsRequest{FileFormat: "SF", FileXSize: columns, FileYSize: rows}
		starts, length := r.sampleRuns(maxBytes)

		total := columns * rows
		if total <= maxBytes/4 {
			if last := starts[len(starts)-1]; last >= total || last+length < total {
				t.Errorf("%dx%d: runs end at %d", columns, rows, last+length)
			}
			for i, start := range starts {
				if start != i*length {
					t.Fatalf("%dx%d: run %d starts at %d", columns, rows, i, start)
				}
			}
			continue
		}

		if read := len(starts) * length * 4; read > maxBytes {
			t.Errorf("%dx%d: reads %d bytes, more than %d", columns, rows, read, maxBytes)
		}
		if starts[0] != 0 || starts[len(starts)-1]+length != total {
			t.Errorf("%dx%d: runs go from %d to %d, not the whole file", columns, rows, starts[0], starts[len(starts)-1]+length)
		}
		ideal := float64(total-length) / float64(len(starts)-1)
		for i, start := range starts {
			if off := math.Abs(float64(start) - ideal*float64(i)); off > float64(max(length, columns)) {
				t.Fatalf("%dx%d: run %d starts at %d, %.0f from an even spread", columns, rows, i, start, off)
			}
		}
	}
}

func TestFindZminMaxSeesTheMiddle(t *testing.T) {
	// Files this size used to have only their first and last rows read.
	for _, rows := range []int{500, 900, 1200, 5000} {
		r := floatRaster(t, 1000, rows, func(_, row int) float32 {
			if row == 0 || row == rows-1 {
				return 0
			}
			return 100 * float32(row) / float32(rows)
		})
		r.FileName, r.Source = "ramp", t.Name()+string(rune(rows))
		if err := r.FindZminMax(4000000); err != nil {
			t.Fatal(err)
		}
		if r.Zmin != 0 || r.Zmax < 95 {
			t.Errorf("%d rows: range is %g to %g, want 0 to about 100", rows, r.Zmin, r.Zmax)
		}
	}
}

func TestFindZminMaxOfLines(t *testing.T) {
	// 200,000 doubles used to have ranges read from outside of the file.
	data := make([]float64, 200000)
	for i := range data {
		data[i] = 5 + 5*float64(i)/float64(len(data)-1)
	}
	contents, err := binary.Append(nil, binary.LittleEndian, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"SD", "CD"} {
		r := RdsRequest{Source: t.Name(), Reader: bytes.NewReader(contents), FileFormat: format, FileType: 1000, FileDataSize: float64(len(contents)), Cxmode: "Re"}
		if err := r.SetLineSize(); err != nil {
			t.Fatal(err)
		}
		if err := r.FindZminMax(1000000); err != nil {
			t.Fatal(err)
		}
		if r.Zmin != 5 || math.Abs(r.Zmax-10) > 1e-4 {
			t.Errorf("%s: range is %g to %g, want 5 to 10", format, r.Zmin, r.Zmax)
		}
	}
}

func TestFindZminMaxIgnoresWhatHasNoScale(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for name, tt := range map[string]struct {
		values     []float32
		zmin, zmax float64
	}{
		"some":    {[]float32{nan, 3, inf, 7, -inf, nan}, 3, 7},
		"nothing": {[]float32{nan, inf, -inf}, 0, 0},
	} {
		r := floatRaster(t, len(tt.values), 1, func(column, _ int) float32 { return tt.values[column] })
		r.Source += name
		if err := r.FindZminMax(1000000); err != nil {
			t.Fatal(err)
		}
		if r.Zmin != tt.zmin || r.Zmax != tt.zmax {
			t.Errorf("%s: range is %g to %g, want %g to %g", name, r.Zmin, r.Zmax, tt.zmin, tt.zmax)
		}
	}
}

func TestFindZminMaxIsPerSource(t *testing.T) {
	for source, value := range map[string]float32{"here/a.tmp": 1, "there/a.tmp": 1000} {
		r := floatRaster(t, 10, 10, func(int, int) float32 { return value })
		r.FileName, r.Source = "a.tmp", source
		if err := r.FindZminMax(1000000); err != nil {
			t.Fatal(err)
		}
		if r.Zmax != float64(value) {
			t.Errorf("%s: zmax is %g, want %g", source, r.Zmax, value)
		}
	}
}

type countingReader struct {
	*bytes.Reader
	reads      atomic.Int64
	goroutines atomic.Int64 // most seen at once
}

func (c *countingReader) ReadAt(p []byte, offset int64) (int, error) {
	c.reads.Add(1)
	c.goroutines.Store(max(c.goroutines.Load(), int64(runtime.NumGoroutine())))
	return c.Reader.ReadAt(p, offset)
}

func TestFindZminMaxOfNarrowFiles(t *testing.T) {
	// This used to start two goroutines for each of the million rows.
	r := floatRaster(t, 1, 1000000, func(_, row int) float32 { return float32(row) })
	reader := &countingReader{Reader: r.Reader.(*bytes.Reader)}
	r.Reader = reader
	var wg sync.WaitGroup
	for range 20 { // requests for the same file share one scan
		wg.Go(func() {
			r := r
			if err := r.FindZminMax(4000000); err != nil || r.Zmin != 0 || r.Zmax != 999999 {
				t.Errorf("range is %g to %g, %v", r.Zmin, r.Zmax, err)
			}
		})
	}
	wg.Wait()
	if got := reader.reads.Load(); got > 1000 {
		t.Errorf("read the file %d times", got)
	}
	if got := reader.goroutines.Load(); got > 1000 {
		t.Errorf("used %d goroutines", got)
	}
}

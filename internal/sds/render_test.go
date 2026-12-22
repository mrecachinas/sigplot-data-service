package sds

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
	"github.com/spectriclabs/sigplot-data-service/internal/image"
)

// newRequest is for a view of a whole raster of random data.
func newRequest(t testing.TB, format string, columns, rows int) RdsRequest {
	t.Helper()
	r := RdsRequest{FileName: t.Name(), Source: t.Name() + format, FileFormat: format, FileXSize: columns, FileYSize: rows, Xsize: columns, Ysize: rows, FileDataOffset: 512}
	r.ApplyBindDefaults()
	random := rand.New(rand.NewPCG(1, 2))
	contents := make([]byte, 512+(columns*rows*r.bitsPerSample()+7)/8)
	for i := range contents[512:] {
		contents[512+i] = byte(random.Uint32())
	}
	r.Reader = bytes.NewReader(contents)
	return r
}

func floats(t testing.TB, r RdsRequest) []float64 {
	t.Helper()
	r.OutputFmt = "SD"
	data, err := ProcessRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	return bluefile.ConvertFileData(data, "SD")
}

// ProcessRequest reads in parallel, starts partway through bytes and skips
// lines it doesn't need. Check it against doing none of that.
func TestProcessRequestMatchesReadingEverything(t *testing.T) {
	const columns, rows = 61, 47
	views := []RdsRequest{
		{Xsize: columns, Ysize: rows, Outxsize: columns, Outysize: rows},
		{Xsize: columns, Ysize: rows, Outxsize: 13, Outysize: 9},
		{Xsize: columns, Ysize: rows, Outxsize: 100, Outysize: 90},
		{Xstart: 3, Ystart: 5, Xsize: 50, Ysize: 31, Outxsize: 7, Outysize: 30},
		{Xstart: 60, Ystart: 46, Xsize: 1, Ysize: 1, Outxsize: 1, Outysize: 1},
	}
	for _, format := range []string{"SP", "CP", "SB", "SI", "CI", "SL", "SF", "CF", "SD", "CD"} {
		file := newRequest(t, format, columns, rows)
		contents := make([]byte, file.Reader.(*bytes.Reader).Len())
		if _, err := file.Reader.ReadAt(contents, 0); err != nil {
			t.Fatal(err)
		}
		all := bluefile.ConvertFileData(contents[512:], format)
		_, complexData := bluefile.GetFileTypeInfo(format)
		perSample := 1
		if complexData {
			perSample = 2
		}

		for _, transform := range image.Transforms {
			for i, view := range views {
				r := file
				r.Transform = transform
				r.Xstart, r.Ystart, r.Xsize, r.Ysize = view.Xstart, view.Ystart, view.Xsize, view.Ysize
				r.Outxsize, r.Outysize = view.Outxsize, view.Outysize

				var want []float64
				for line := range r.Outysize {
					start, end := r.inputLines(line)
					thinned := make([]float64, (end-start)*r.Outxsize)
					for y := start; y < end; y++ {
						first := (y*columns + r.Xstart) * perSample
						row := slices.Clone(all[first : first+r.Xsize*perSample])
						image.DownSampleLineInX(image.ApplyCXmode(row, r.Cxmode, complexData), r.Outxsize, transform, thinned, y-start)
					}
					want = append(want, image.DownSampleLineInY(thinned, r.Outxsize, transform)...)
				}
				got := floats(t, r)
				if !slices.EqualFunc(got, want, func(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }) {
					t.Errorf("%s %s view %d is different", format, transform, i)
				}
			}
		}
	}
}

func TestProcessRequestDrawsMissingDataAsZeros(t *testing.T) {
	r := newRequest(t, "SB", 10, 10)
	r.Reader = bytes.NewReader(slices.Concat(make([]byte, 512), bytes.Repeat([]byte{7}, 55)))
	r.Outxsize, r.Outysize = 10, 10
	got := floats(t, r)
	want := append(slices.Repeat([]float64{7}, 55), make([]float64, 45)...)
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

type brokenReader struct{ io.ReaderAt }

func (b brokenReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset+int64(len(p)) > 600 {
		return 0, errors.New("disk on fire")
	}
	return b.ReaderAt.ReadAt(p, offset)
}

// The result would be cached, so an error that might go away has to fail the
// request.
func TestReadErrorsAreReported(t *testing.T) {
	r := newRequest(t, "SB", 10, 100)
	r.Reader = brokenReader{r.Reader}
	r.Outxsize, r.Outysize, r.Outzsize = 10, 100, 10
	if _, err := ProcessRequest(r); err == nil {
		t.Error("no error from ProcessRequest")
	}
	if err := r.FindZminMax(1000); err == nil {
		t.Error("no error from FindZminMax")
	}
	r.Xsize = 1
	if _, err := ProcessLineRequest(r, "rdsycut"); err == nil {
		t.Error("no error from ProcessLineRequest")
	}
}

func TestLinesStayOnTheirSideOfThePlot(t *testing.T) {
	values := []float32{0, 1000, 0, -1000, 0}
	contents, err := binary.Append(make([]byte, 512), binary.LittleEndian, values)
	if err != nil {
		t.Fatal(err)
	}
	r := RdsRequest{
		Reader: bytes.NewReader(contents), FileFormat: "SF", FileDataOffset: 512, FileXSize: 5, FileYSize: 1,
		Xsize: 5, Ysize: 1, Outxsize: 5, Outzsize: 301, Zmin: 0, Zmax: 5,
	}
	data, err := ProcessLineRequest(r, "lds")
	if err != nil {
		t.Fatal(err)
	}
	pixels := make([]int16, len(data)/2)
	if _, err := binary.Decode(data, binary.LittleEndian, pixels); err != nil {
		t.Fatal(err)
	}
	// Smaller is higher up. The plot is pixels 0 to 300.
	if z := pixels[len(pixels)/2:]; z[1] >= 0 || z[3] <= 300 {
		t.Errorf("z pixels = %d, want the second above the plot and the fourth below it", z)
	}
}

func TestLineErrors(t *testing.T) {
	packed := newRequest(t, "SP", 16, 4)
	packed.Xsize, packed.Outxsize, packed.Outzsize = 1, 4, 4
	short := newRequest(t, "SB", 10, 4)
	short.Reader = bytes.NewReader(make([]byte, 512+15))
	short.Outxsize, short.Outzsize = 4, 4
	for _, tt := range []struct {
		request RdsRequest
		cutType string
		want    string
	}{
		{packed, "rdsycut", "SP"},
		{packed, "bogus", "unknown cut type"},
		{short, "rdsycut", "ends before row 2"},
	} {
		if _, err := ProcessLineRequest(tt.request, tt.cutType); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error is %v, want something about %q", tt.cutType, err, tt.want)
		}
	}
}

func TestParallelPassesOnPanics(t *testing.T) {
	defer func() {
		if got := recover(); got != "oh no" {
			t.Errorf("recovered %v", got)
		}
	}()
	_ = parallel(100, func() func(int) error {
		return func(i int) error {
			if i == 50 {
				panic("oh no")
			}
			return nil
		}
	})
	t.Error("no panic")
}

func BenchmarkProcessRequest(b *testing.B) {
	for _, size := range []int{500, 8000} {
		for _, transform := range []string{"first", "max"} {
			r := newRequest(b, "SF", size, size)
			r.Outxsize, r.Outysize, r.Transform, r.Zmax = 500, 500, transform, 1
			b.Run(fmt.Sprintf("%dx%d to 500x500/%s", size, size, transform), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := ProcessRequest(r); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

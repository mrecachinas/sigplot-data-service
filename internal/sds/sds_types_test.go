package sds

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
)

func TestComputeRequestSizes(t *testing.T) {
	for _, r := range []RdsRequest{
		{X1: 10, X2: 50, Y1: 5, Y2: 25},
		{X1: 50, X2: 10, Y1: 25, Y2: 5},
	} {
		r.ComputeRequestSizes()
		if r.Xstart != 10 || r.Ystart != 5 || r.Xsize != 40 || r.Ysize != 20 {
			t.Errorf("got %d,%d size %d,%d; want 10,5 size 40,20", r.Xstart, r.Ystart, r.Xsize, r.Ysize)
		}
	}
}

func TestComputeTileSizes(t *testing.T) {
	r := RdsRequest{TileX: 1, TileY: 2, TileXSize: 100, TileYSize: 200, DecXMode: 3, DecYMode: 1}
	if err := r.ComputeTileSizes(); err != nil {
		t.Fatal(err)
	}
	if r.DecX != 4 || r.Xstart != 400 || r.Xsize != 400 || r.Outxsize != 100 {
		t.Errorf("x: decimated by %d from %d, size %d, output %d", r.DecX, r.Xstart, r.Xsize, r.Outxsize)
	}
	if r.DecY != 1 || r.Ystart != 400 || r.Ysize != 200 || r.Outysize != 200 {
		t.Errorf("y: decimated by %d from %d, size %d, output %d", r.DecY, r.Ystart, r.Ysize, r.Outysize)
	}
}

func TestComputeTileSizesErrors(t *testing.T) {
	const wraps = math.MaxInt/50 + 1 // times 100 is negative
	for _, r := range []RdsRequest{
		{DecXMode: 0, DecYMode: 1},
		{DecXMode: 1, DecYMode: 11},
		{DecXMode: 1, DecYMode: 1, TileX: -1},
		{DecXMode: 1, DecYMode: 1, TileX: wraps},
		{DecXMode: 1, DecYMode: 1, TileY: wraps},
		{DecXMode: 10, DecYMode: 1, TileX: math.MaxInt / 512 / 100},
	} {
		r.TileXSize, r.TileYSize = 100, 100
		if err := r.ComputeTileSizes(); err == nil {
			t.Errorf("no error for modes %d,%d and tile %d,%d", r.DecXMode, r.DecYMode, r.TileX, r.TileY)
		}
	}
}

func TestFileSize(t *testing.T) {
	tests := []struct {
		format        string
		bytes         float64
		columns, rows int
	}{
		{"SP", 50, 40, 10},
		{"SB", 400, 40, 10},
		{"SF", 1600, 40, 10},
		{"CF", 3200, 40, 10},
		{"CD", 6400, 40, 10},
		{"SI", 819, 40, 10}, // drops the partial row at the end
	}
	for _, tt := range tests {
		r := RdsRequest{FileFormat: tt.format, FileDataSize: tt.bytes, FileType: 2000, FileXSize: tt.columns}
		if err := r.SetRasterSize(); err != nil || r.FileYSize != tt.rows {
			t.Errorf("%s raster has %d rows, %v; want %d", tt.format, r.FileYSize, err, tt.rows)
		}
	}

	line := RdsRequest{FileFormat: "CF", FileDataSize: 800, FileType: 1000}
	if err := line.SetLineSize(); err != nil || line.FileXSize != 100 || line.FileYSize != 1 {
		t.Errorf("CF line is %d by %d, %v; want 100 by 1", line.FileXSize, line.FileYSize, err)
	}
	if err := line.SetRasterSize(); err == nil {
		t.Error("no error for a raster of a type 1000 file without a subsize")
	}
	line.Subsize = 25
	if err := line.SetRasterSize(); err != nil || line.FileYSize != 4 {
		t.Errorf("CF line in rows of 25 has %d rows, %v; want 4", line.FileYSize, err)
	}
	raster := RdsRequest{FileFormat: "SB", FileDataSize: 100, FileType: 2000}
	if err := raster.SetLineSize(); err == nil {
		t.Error("no error for a line plot of a type 2000 file")
	}
	if err := raster.SetRasterSize(); err == nil {
		t.Error("no error for a raster with a subsize of 0")
	}
}

func TestProcessBlueFileHeaderErrors(t *testing.T) {
	tests := []struct {
		name string
		edit func(*bluefile.BlueHeader)
		cut  int
	}{
		{name: "valid"},
		{name: "cut short", cut: 100},
		{name: "unknown format", edit: func(h *bluefile.BlueHeader) { h.Format = [2]byte{'S', 'X'} }},
		{name: "negative start", edit: func(h *bluefile.BlueHeader) { h.DataStart = -1 }},
		{name: "size is NaN", edit: func(h *bluefile.BlueHeader) { h.DataSize = math.NaN() }},
		{name: "size is infinite", edit: func(h *bluefile.BlueHeader) { h.DataSize = math.Inf(1) }},
	}
	for _, tt := range tests {
		header := bluefile.BlueHeader{Format: [2]byte{'S', 'B'}, DataStart: 512, DataSize: 100}
		if tt.edit != nil {
			tt.edit(&header)
		}
		contents, err := binary.Append(nil, binary.LittleEndian, header)
		if err != nil {
			t.Fatal(err)
		}
		r := RdsRequest{Reader: bytes.NewReader(contents[:len(contents)-tt.cut])}
		if err := r.ProcessBlueFileHeader(); (err == nil) != (tt.name == "valid") {
			t.Errorf("%s: error is %v", tt.name, err)
		}
	}
}

func TestApplyBindDefaults(t *testing.T) {
	defaults := RdsRequest{Transform: "first", Cxmode: "Re", ColorMap: "Ramp Colormap", OutputFmt: "RGBA"}
	for name, tt := range map[string]struct{ in, want RdsRequest }{
		"nothing given": {RdsRequest{}, defaults},
		"unknown names": {RdsRequest{Transform: "bogus", Cxmode: "bogus"}, defaults},
		"all given": {
			RdsRequest{Transform: "absmax", Cxmode: "L2", ColorMap: "Greyscale", OutputFmt: "SF"},
			RdsRequest{Transform: "absmax", Cxmode: "L2", ColorMap: "Greyscale", OutputFmt: "SF"},
		},
	} {
		tt.in.ApplyBindDefaults()
		if tt.in != tt.want {
			t.Errorf("%s: got %+v, want %+v", name, tt.in, tt.want)
		}
	}
}

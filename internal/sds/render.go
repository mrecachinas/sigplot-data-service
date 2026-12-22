package sds

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"slices"
	"sync/atomic"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
	"github.com/spectriclabs/sigplot-data-service/internal/image"
)

// sampleReader reads samples from a request's file. It reuses its buffers, so
// each goroutine needs its own.
type sampleReader struct {
	request *RdsRequest
	raw     []byte
	values  []float64
}

// read returns n samples starting at the given one, after applying cxmode. They
// are only good until the next call. If the file ends early, only the first
// valid samples are from the file and the rest are as if it held zeros.
func (s *sampleReader) read(first, n int) (values []float64, valid int, err error) {
	bits := s.request.bitsPerSample()
	firstByte := first * bits / 8
	size := ((first+n)*bits+7)/8 - firstByte
	s.raw = slices.Grow(s.raw[:0], size)[:size]
	got, err := s.request.Reader.ReadAt(s.raw, int64(s.request.FileDataOffset+firstByte))
	if got < size && err != io.EOF {
		return nil, 0, withoutServerPath(s.request.FileName, err)
	}
	clear(s.raw[got:])

	// Packed samples can start and end partway through a byte.
	skip := first * bits % 8
	valid = min(n, max(0, got*8-skip)/bits)

	s.values = bluefile.AppendFileData(s.values[:0], s.raw, s.request.FileFormat)
	values = s.values
	bytesPerAtom, complexData := bluefile.GetFileTypeInfo(s.request.FileFormat)
	if bytesPerAtom < 1 {
		values = values[skip : skip+n*bits]
	}
	return image.ApplyCXmode(values, s.request.Cxmode, complexData), valid, nil
}

// ProcessRequest draws the requested part of a raster at the output size.
func ProcessRequest(request RdsRequest) ([]byte, error) {
	if request.Outxsize < 1 || request.Outysize < 1 {
		return nil, nil // the sliver left over at the edge of a decimated file
	}
	output := make([]float64, request.Outxsize*request.Outysize)
	var incomplete atomic.Int64

	err := parallel(request.Outysize, func() func(int) error {
		reader := sampleReader{request: &request}
		var thinned []float64
		return func(outputLine int) error {
			startLine, endLine := request.inputLines(outputLine)
			if request.Transform == "first" {
				endLine = startLine + 1 // the rest would be thrown away
			}
			size := (endLine - startLine) * request.Outxsize
			thinned = slices.Grow(thinned[:0], size)[:size]
			for line := startLine; line < endLine; line++ {
				values, valid, err := reader.read(line*request.FileXSize+request.Xstart, request.Xsize)
				if err != nil {
					return err
				}
				if valid < request.Xsize {
					incomplete.Add(1)
				}
				image.DownSampleLineInX(values, request.Outxsize, request.Transform, thinned, line-startLine)
			}
			copy(output[outputLine*request.Outxsize:], image.DownSampleLineInY(thinned, request.Outxsize, request.Transform))
			return nil
		}
	})
	if err != nil {
		return nil, err
	}
	if n := incomplete.Load(); n > 0 {
		log.Printf("%s: %d lines are cut short; drawing what is missing as zeros", request.FileName, n)
	}
	return image.CreateOutput(output, request.OutputFmt, request.Zmin, request.Zmax, request.ColorMap), nil
}

// inputLines returns the range of file lines that are combined into one line of
// output.
func (request *RdsRequest) inputLines(outputLine int) (start, end int) {
	lastLine := request.Ystart + request.Ysize
	perOutput := float64(request.Ysize) / float64(request.Outysize)
	if perOutput > 1 {
		if outputLine == request.Outysize-1 {
			// Work backwards from the last line.
			return lastLine - int(math.Ceil(perOutput)), lastLine
		}
		start = request.Ystart + int(math.Round(float64(outputLine)*perOutput))
		end = request.Ystart + int(math.Round(float64(outputLine+1)*perOutput))
		return start, end
	}
	start = min(request.Ystart+int(math.Round(float64(outputLine)*perOutput)), lastLine-1)
	return start, start + 1
}

// ProcessLineRequest reduces a line to the pixels it passes through, leaving
// out repeats. It returns all of the x pixels followed by all of the z pixels.
func ProcessLineRequest(request RdsRequest, cutType string) ([]byte, error) {
	reader := sampleReader{request: &request}
	first := request.Ystart*request.FileXSize + request.Xstart
	var values []float64
	switch cutType {
	case "rdsxcut", "lds":
		all, valid, err := reader.read(first, request.Xsize)
		if err != nil {
			return nil, err
		}
		if valid < request.Xsize {
			return nil, fmt.Errorf("the file ends at sample %d", first+valid)
		}
		values = all
	case "rdsycut":
		if request.bitsPerSample() < 8 {
			return nil, errors.New("y cut for SP data is not supported")
		}
		values = make([]float64, request.Ysize)
		for i := range values {
			sample, valid, err := reader.read(first+i*request.FileXSize, 1)
			if err != nil {
				return nil, err
			}
			if valid < 1 {
				return nil, fmt.Errorf("the file ends before row %d", request.Ystart+i)
			}
			values[i] = sample[0]
		}
	default:
		return nil, fmt.Errorf("unknown cut type %q", cutType)
	}

	xratio := float64(len(values)) / float64(request.Outxsize-1)
	zratio := (request.Zmax - request.Zmin) / float64(request.Outzsize-1)
	xpixels := make([]int16, 0, 2*len(values)) // room to append the z pixels
	zpixels := make([]int16, 0, len(values))
	for i, v := range values {
		x := pixel(float64(i) / xratio)
		z := pixel((request.Zmax - v) / zratio)
		if n := len(xpixels); n > 0 && xpixels[n-1] == x && zpixels[n-1] == z {
			continue
		}
		xpixels = append(xpixels, x)
		zpixels = append(zpixels, z)
	}
	return binary.Append(nil, binary.LittleEndian, append(xpixels, zpixels...))
}

// pixel rounds v to a pixel. Points too far off the plot for an int16 are kept
// on the side they are on; wrapping around would draw them on the other side.
func pixel(v float64) int16 {
	if math.IsNaN(v) {
		return 0
	}
	return int16(max(math.MinInt16, min(math.MaxInt16, math.Round(v))))
}

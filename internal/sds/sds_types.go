package sds

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"slices"

	"github.com/spectriclabs/sigplot-data-service/internal/bluefile"
	"github.com/spectriclabs/sigplot-data-service/internal/image"
)

// RdsRequest is a request for a view of a BLUE file. The caller fills in the
// first group of fields, the file's header supplies the second, and the rest is
// worked out from those.
type RdsRequest struct {
	FileName  string
	TileXSize int
	TileYSize int
	DecXMode  int
	DecYMode  int
	TileX     int
	TileY     int
	X1        int
	X2        int
	Y1        int
	Y2        int
	Subsize   int // row length to use instead of the file's own, if positive
	Transform string
	ColorMap  string
	Cxmode    string
	OutputFmt string
	Zset      bool // Zmin and Zmax were given

	Reader         io.ReaderAt
	Source         string // identifies the file and its version, for caching
	FileFormat     string
	FileType       int
	FileXSize      int
	FileYSize      int
	FileDataSize   float64
	FileDataOffset int
	Filexstart     float64
	Filexdelta     float64
	Fileystart     float64
	Fileydelta     float64

	DecX     int
	DecY     int
	Outxsize int
	Outysize int
	Outzsize int
	Zmin     float64
	Zmax     float64
	Xstart   int
	Xsize    int
	Ystart   int
	Ysize    int
}

// ApplyBindDefaults fills in options that the request left out or that SDS
// doesn't know.
func (request *RdsRequest) ApplyBindDefaults() {
	request.Transform = knownOr("transform", request.Transform, image.Transforms, "first")
	request.Cxmode = knownOr("cxmode", request.Cxmode, image.CXModes, "Re")
	if request.ColorMap == "" {
		request.ColorMap = image.DefaultColorMap
	}
	if request.OutputFmt == "" {
		request.OutputFmt = "RGBA"
	}
}

func knownOr(option, value string, known []string, fallback string) string {
	if slices.Contains(known, value) {
		return value
	}
	if value != "" {
		log.Printf("Unknown %s %q, using %q", option, value, fallback)
	}
	return fallback
}

// ComputeTileSizes works out which part of the file the requested tile covers.
func (request *RdsRequest) ComputeTileSizes() (err error) {
	request.DecX, request.Xstart, request.Xsize, err = tileSpan("X", request.DecXMode, request.TileX, request.TileXSize)
	if err != nil {
		return err
	}
	request.DecY, request.Ystart, request.Ysize, err = tileSpan("Y", request.DecYMode, request.TileY, request.TileYSize)
	if err != nil {
		return err
	}
	request.Outxsize = request.TileXSize
	request.Outysize = request.TileYSize
	return nil
}

// tileSpan returns the decimation of a tile along one axis, where the tile
// starts in the file and how much of the file it covers.
func tileSpan(axis string, mode, tile, tileSize int) (dec, start, size int, err error) {
	if mode < 1 || mode > 10 {
		return 0, 0, 0, fmt.Errorf("dec%sMode must be 1 to 10; given %d", axis, mode)
	}
	dec = 1 << (mode - 1)
	size = tileSize * dec
	// Reject a tile number that would overflow. It would wrap around to before
	// the start of the file.
	if tile < 0 || tile >= math.MaxInt/size {
		return 0, 0, 0, fmt.Errorf("tile%s is out of range; given %d", axis, tile)
	}
	return dec, tile * size, size, nil
}

func (request *RdsRequest) ComputeRequestSizes() {
	request.Xstart = min(request.X1, request.X2)
	request.Ystart = min(request.Y1, request.Y2)
	request.Xsize = max(request.X1, request.X2) - request.Xstart
	request.Ysize = max(request.Y1, request.Y2) - request.Ystart
}

// maxFileBytes keeps offsets, counted in bits, well inside an int64.
const maxFileBytes = 1 << 48

// ProcessBlueFileHeader reads the file's header.
func (request *RdsRequest) ProcessBlueFileHeader() error {
	var header bluefile.BlueHeader
	section := io.NewSectionReader(request.Reader, 0, int64(binary.Size(header)))
	if err := binary.Read(section, binary.LittleEndian, &header); err != nil {
		return fmt.Errorf("failed to read the file header: %w", err)
	}

	request.FileFormat = string(header.Format[:])
	request.FileType = int(header.FileType)
	request.FileXSize = int(header.Subsize)
	request.Filexstart = header.Xstart
	request.Filexdelta = header.Xdelta
	request.Fileystart = header.Ystart
	request.Fileydelta = header.Ydelta
	request.FileDataOffset = int(header.DataStart)
	request.FileDataSize = header.DataSize

	if request.bitsPerSample() == 0 {
		return fmt.Errorf("data format %q is not supported", request.FileFormat)
	}
	// Written so that NaN fails too.
	if !(header.DataStart >= 0 && header.DataSize >= 0 && header.DataStart+header.DataSize <= maxFileBytes) {
		return fmt.Errorf("bad header: data starts at %g and is %g bytes long", header.DataStart, header.DataSize)
	}
	return nil
}

// bitsPerSample is the size of a sample in the file, or 0 if SDS can't read its
// format. It is in bits because packed samples are smaller than a byte.
func (request *RdsRequest) bitsPerSample() int {
	bytesPerAtom, complexData := bluefile.GetFileTypeInfo(request.FileFormat)
	bits := int(bytesPerAtom * 8)
	if complexData {
		bits *= 2
	}
	return bits
}

func (request *RdsRequest) samples() int {
	return int(request.FileDataSize) * 8 / request.bitsPerSample()
}

// SetRasterSize works out how many rows and columns the file has.
func (request *RdsRequest) SetRasterSize() error {
	if request.Subsize > 0 {
		request.FileXSize = request.Subsize
	} else if request.FileType == 1000 {
		return errors.New("for type 1000 files, a subsize needs to be set")
	}
	if request.FileXSize < 1 {
		return fmt.Errorf("bad header: subsize is %d", request.FileXSize)
	}
	request.FileYSize = request.samples() / request.FileXSize
	return nil
}

// SetLineSize treats the whole file as a single line.
func (request *RdsRequest) SetLineSize() error {
	if request.FileType != 1000 {
		return errors.New("line plots only support type 1000 files")
	}
	request.FileXSize = request.samples()
	request.FileYSize = 1
	return nil
}

const MaxOutputSize = 4096

func ValidateOutputSize(name string, size int) error {
	if size < 1 {
		return fmt.Errorf("%s %d must be >= 1", name, size)
	}
	if size > MaxOutputSize {
		return fmt.Errorf("%s %d must be <= %d", name, size, MaxOutputSize)
	}
	return nil
}

type File struct {
	Filename string `json:"filename"`
	Type     string `json:"type"`
}

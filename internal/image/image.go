package image

import (
	"encoding/binary"
	"log"
	"math"
	"slices"
)

// CXModes are the accepted cxmode names; Transforms are the accepted transform
// names. SigPlot and the README say "absmax", but older clients may still send
// "maxabs".
var (
	CXModes    = []string{"Ma", "Ph", "Re", "Im", "IR", "Lo", "L2"}
	Transforms = []string{"first", "mean", "min", "max", "absmax", "maxabs"}
)

// Smallest value taken into a logarithm.
const loThresh = 1.0e-20

// ApplyCXmode reduces each sample to the one value that gets plotted. Unknown
// modes act like "Re". It works in place, so datain must not be used again.
func ApplyCXmode(datain []float64, cxmode string, complexData bool) []float64 {
	if !complexData {
		switch cxmode {
		case "Ma":
			for i, v := range datain {
				datain[i] = math.Abs(v)
			}
		case "Ph":
			for i, v := range datain {
				datain[i] = math.Atan2(0, v)
			}
		case "Im":
			clear(datain)
		case "Lo":
			for i, v := range datain {
				datain[i] = 10 * math.Log10(max(v, loThresh))
			}
		case "L2":
			for i, v := range datain {
				datain[i] = 20 * math.Log10(max(v, loThresh))
			}
		}
		return datain
	}

	out := datain[:len(datain)/2]
	switch cxmode {
	case "Ma", "IR":
		for i := range out {
			re, im := datain[2*i], datain[2*i+1]
			out[i] = math.Sqrt(re*re + im*im)
		}
	case "Ph":
		for i := range out {
			out[i] = math.Atan2(datain[2*i+1], datain[2*i])
		}
	case "Im":
		for i := range out {
			out[i] = datain[2*i+1]
		}
	case "Lo":
		for i := range out {
			re, im := datain[2*i], datain[2*i+1]
			out[i] = 10 * math.Log10(max(re*re+im*im, loThresh))
		}
	case "L2":
		for i := range out {
			re, im := datain[2*i], datain[2*i+1]
			out[i] = 20 * math.Log10(max(re*re+im*im, loThresh))
		}
	default:
		for i := range out {
			out[i] = datain[2*i]
		}
	}
	return out
}

func DownSampleLineInY(datain []float64, outxsize int, transform string) []float64 {
	numLines := len(datain) / outxsize
	processSlice := make([]float64, numLines)
	outData := make([]float64, outxsize)
	for x := range outData {
		for y := range processSlice {
			processSlice[y] = datain[y*outxsize+x]
		}
		outData[x] = Transform(processSlice, transform)
	}
	return outData
}

func DownSampleLineInX(datain []float64, outxsize int, transform string, outData []float64, outLineNum int) {
	xelementsperoutput := float64(len(datain)) / float64(outxsize)
	if xelementsperoutput > 1 {
		for x := 0; x < outxsize; x++ {
			var startelement int
			var endelement int
			if x != (outxsize - 1) {
				startelement = int(math.Round(float64(x) * xelementsperoutput))
				endelement = int(math.Round(float64(x+1) * xelementsperoutput))
			} else {
				endelement = len(datain)
				startelement = endelement - int(math.Ceil(xelementsperoutput))
			}

			outData[outLineNum*outxsize+x] = Transform(datain[startelement:endelement], transform)

		}
	} else {

		for x := 0; x < outxsize; x++ {
			index := int(math.Floor(float64(x) * xelementsperoutput))
			outData[outLineNum*outxsize+x] = datain[index]
		}
	}
}

// Transform reduces dataIn, which must not be empty, to one value. Unknown
// transforms act like "first". NaNs are skipped where possible and otherwise
// become 0. Don't log here: this runs once per output pixel.
func Transform(dataIn []float64, transform string) float64 {
	var num float64
	switch transform {
	case "mean":
		for _, v := range dataIn {
			num += v
		}
		num /= float64(len(dataIn))
	case "max":
		num = math.Inf(-1)
		for _, v := range dataIn {
			if v > num {
				num = v
			}
		}
		if num == math.Inf(-1) && !slices.Contains(dataIn, num) {
			return 0 // all NaN
		}
	case "min":
		num = math.Inf(1)
		for _, v := range dataIn {
			if v < num {
				num = v
			}
		}
		if num == math.Inf(1) && !slices.Contains(dataIn, num) {
			return 0 // all NaN
		}
	case "absmax", "maxabs":
		for _, v := range dataIn {
			if a := math.Abs(v); a > num {
				num = a
			}
		}
	default:
		num = dataIn[0]
	}
	if math.IsNaN(num) {
		return 0
	}
	return num
}

func CreateOutput(dataIn []float64, fileFormat string, zmin, zmax float64, colorMap string) []byte {
	if fileFormat == "RGBA" {
		colors := palette(colorMap)
		fscale := float64(len(colors)) / math.Abs(zmax-zmin)
		maxIndex := len(colors) - 1
		output := make([]byte, len(dataIn)*4)
		for i, v := range dataIn {
			n := (v - zmin) * fscale
			var ci int
			if math.IsNaN(n) || n <= 0 {
				ci = 0
			} else if n > float64(maxIndex) {
				ci = maxIndex
			} else {
				ci = int(n)
			}
			copy(output[i*4:], colors[ci][:])
		}
		return output
	}

	var mode byte
	if len(fileFormat) >= 2 {
		mode = fileFormat[1]
	}
	switch mode {
	case 'B':
		output := make([]byte, len(dataIn))
		for i, v := range dataIn {
			output[i] = byte(int8(math.Round(v)))
		}
		return output
	case 'I':
		output := make([]byte, len(dataIn)*2)
		for i, v := range dataIn {
			binary.LittleEndian.PutUint16(output[i*2:], uint16(int16(math.Round(v))))
		}
		return output
	case 'L':
		output := make([]byte, len(dataIn)*4)
		for i, v := range dataIn {
			binary.LittleEndian.PutUint32(output[i*4:], uint32(int32(math.Round(v))))
		}
		return output
	case 'F':
		output := make([]byte, len(dataIn)*4)
		for i, v := range dataIn {
			binary.LittleEndian.PutUint32(output[i*4:], math.Float32bits(float32(v)))
		}
		return output
	case 'D':
		output := make([]byte, len(dataIn)*8)
		for i, v := range dataIn {
			binary.LittleEndian.PutUint64(output[i*8:], math.Float64bits(v))
		}
		return output
	case 'P':
		output := make([]byte, (len(dataIn)+7)/8)
		for i, v := range dataIn {
			if v > 0 {
				output[i/8] |= 0x80 >> (i % 8)
			}
		}
		return output
	default:
		log.Printf("Unsupported output type %q", fileFormat)
		return nil
	}
}

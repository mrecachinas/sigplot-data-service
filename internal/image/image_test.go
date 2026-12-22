package image

import (
	"bytes"
	"math"
	"slices"
	"testing"
)

func TestTransform(t *testing.T) {
	tests := []struct {
		name      string
		data      []float64
		transform string
		want      float64
	}{
		{"mean of ints", []float64{1, 2, 3, 4, 5}, "mean", 3.0},
		{"mean single", []float64{42}, "mean", 42.0},
		{"max", []float64{1, 5, 3, 2, 4}, "max", 5.0},
		{"max negative", []float64{-10, -5, -1}, "max", -1.0},
		{"min", []float64{1, 5, 3, 2, 4}, "min", 1.0},
		{"min negative", []float64{-10, -5, -1}, "min", -10.0},
		{"absmax", []float64{1, -5, 3}, "absmax", 5.0},
		{"absmax all negative", []float64{-1, -2, -3}, "absmax", 3.0},
		{"maxabs is absmax", []float64{1, -5, 3}, "maxabs", 5.0},
		{"first", []float64{7, 8, 9}, "first", 7.0},
		{"first single", []float64{99}, "first", 99.0},
		{"unknown defaults to first", []float64{10, 20}, "bogus", 10.0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Transform(tt.data, tt.transform)
			if got != tt.want {
				t.Errorf("Transform(%v, %q) = %v, want %v", tt.data, tt.transform, got, tt.want)
			}
		})
	}
}

func TestTransformNaN(t *testing.T) {
	data := []float64{math.NaN()}
	for _, tr := range Transforms {
		t.Run(tr, func(t *testing.T) {
			got := Transform(data, tr)
			if got != 0 {
				t.Errorf("Transform(NaN, %q) = %v, want 0", tr, got)
			}
		})
	}
}

func TestTransformSkipsNaNForExtrema(t *testing.T) {
	tests := []struct {
		name      string
		data      []float64
		transform string
		want      float64
	}{
		{"max leading NaN", []float64{math.NaN(), -2, 5, 1}, "max", 5},
		{"min leading NaN", []float64{math.NaN(), -2, 5, 1}, "min", -2},
		{"absmax leading NaN", []float64{math.NaN(), -2, 5, 1}, "absmax", 5},
		{"max all NaN", []float64{math.NaN(), math.NaN()}, "max", 0},
		{"min all NaN", []float64{math.NaN(), math.NaN()}, "min", 0},
		{"absmax all NaN", []float64{math.NaN(), math.NaN()}, "absmax", 0},
		{"max of -Inf", []float64{math.NaN(), math.Inf(-1)}, "max", math.Inf(-1)},
		{"min of +Inf", []float64{math.NaN(), math.Inf(1)}, "min", math.Inf(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Transform(tt.data, tt.transform); got != tt.want {
				t.Fatalf("Transform(%q) = %v, want %v", tt.transform, got, tt.want)
			}
		})
	}
}

func TestApplyCXmode(t *testing.T) {
	phase := math.Atan2(4, 3)
	tests := []struct {
		mode    string
		complex bool
		in      []float64
		want    []float64
	}{
		{"Ma", true, []float64{3, 4, 0, 5}, []float64{5, 5}},
		{"IR", true, []float64{3, 4, 0, 5}, []float64{5, 5}},
		{"Ph", true, []float64{3, 4}, []float64{phase}},
		{"Re", true, []float64{3, 4, 0, 5}, []float64{3, 0}},
		{"Im", true, []float64{3, 4, 0, 5}, []float64{4, 5}},
		{"Lo", true, []float64{0, 10, 0, 0}, []float64{20, -200}},
		{"L2", true, []float64{0, 10, 0, 0}, []float64{40, -400}},
		{"bogus", true, []float64{3, 4}, []float64{3}},
		{"Ma", false, []float64{-3, 5, 0}, []float64{3, 5, 0}},
		{"IR", false, []float64{-3, 5, 0}, []float64{-3, 5, 0}},
		{"Ph", false, []float64{-3, 5}, []float64{math.Pi, 0}},
		{"Re", false, []float64{-3, 5, 0}, []float64{-3, 5, 0}},
		{"Im", false, []float64{-3, 5, 0}, []float64{0, 0, 0}},
		{"Lo", false, []float64{100, -1}, []float64{20, -200}},
		{"L2", false, []float64{100, -1}, []float64{40, -400}},
		{"bogus", false, []float64{-3, 5}, []float64{-3, 5}},
	}
	for _, tt := range tests {
		got := ApplyCXmode(slices.Clone(tt.in), tt.mode, tt.complex)
		if !slices.EqualFunc(got, tt.want, func(a, b float64) bool { return math.Abs(a-b) < 1e-10 }) {
			t.Errorf("ApplyCXmode(%v, %q, %v) = %v, want %v", tt.in, tt.mode, tt.complex, got, tt.want)
		}
	}
}

func TestDownSampleLineInX(t *testing.T) {
	tests := []struct {
		name      string
		in        []float64
		transform string
		want      []float64
	}{
		{"compress", []float64{1, 2, 3, 4, 5, 6}, "mean", []float64{1.5, 3.5, 5.5}},
		{"expand", []float64{1, 2, 3}, "first", []float64{1, 1, 2, 2, 3, 3}},
	}
	for _, tt := range tests {
		// Write to the second line to check that the first is left alone.
		out := make([]float64, 2*len(tt.want))
		DownSampleLineInX(tt.in, len(tt.want), tt.transform, out, 1)
		if want := append(make([]float64, len(tt.want)), tt.want...); !slices.Equal(out, want) {
			t.Errorf("%s: got %v, want %v", tt.name, out, want)
		}
	}
}

func TestDownSampleLineInY(t *testing.T) {
	data := []float64{1, 2, 3, 4, 5, 6}
	out := DownSampleLineInY(data, 3, "mean")
	if len(out) != 3 {
		t.Fatalf("len = %d, want 3", len(out))
	}
	expected := []float64{2.5, 3.5, 4.5}
	for i, want := range expected {
		if math.Abs(out[i]-want) > 1e-10 {
			t.Errorf("out[%d] = %v, want %v", i, out[i], want)
		}
	}
}

func TestDownSampleLineInYSingleLine(t *testing.T) {
	data := []float64{10, 20, 30}
	out := DownSampleLineInY(data, 3, "first")
	if len(out) != 3 {
		t.Fatalf("len = %d, want 3", len(out))
	}
	for i, want := range data {
		if out[i] != want {
			t.Errorf("out[%d] = %v, want %v", i, out[i], want)
		}
	}
}

func TestCreateOutputRGBA(t *testing.T) {
	data := []float64{0, 0.5, 1.0}
	out := CreateOutput(data, "RGBA", 0, 1.0, "Greyscale")
	if len(out) != 12 {
		t.Fatalf("len = %d, want 12", len(out))
	}
	for i := 0; i < 3; i++ {
		alpha := out[i*4+3]
		if alpha != 255 {
			t.Errorf("pixel %d alpha = %d, want 255", i, alpha)
		}
	}
}

func TestCreateOutputRGBAEqualZminZmax(t *testing.T) {
	colors := palette("Greyscale")
	out := CreateOutput([]float64{4, 5, 6}, "RGBA", 5, 5, "Greyscale")
	wantIndexes := []int{0, 0, len(colors) - 1}
	assertRGBAIndexes(t, out, colors, wantIndexes)
}

func TestCreateOutputRGBASpecialValues(t *testing.T) {
	colors := palette("Greyscale")
	out := CreateOutput([]float64{
		math.Inf(1),
		math.Inf(-1),
		math.NaN(),
		1e30,
		-1e30,
	}, "RGBA", 0, 1, "Greyscale")
	wantIndexes := []int{len(colors) - 1, 0, 0, len(colors) - 1, 0}
	assertRGBAIndexes(t, out, colors, wantIndexes)
}

func TestCreateOutputRGBAReversedRangeMatchesSigplot(t *testing.T) {
	colors := palette("Greyscale")
	out := CreateOutput([]float64{10, 15, 0}, "RGBA", 10, 0, "Greyscale")
	wantIndexes := []int{0, 250, 0}
	assertRGBAIndexes(t, out, colors, wantIndexes)
}

func TestCreateOutputPackedBits(t *testing.T) {
	for n := 1; n <= 17; n++ {
		data := make([]float64, n)
		for i := range data {
			if i%3 != 1 {
				data[i] = 1
			}
		}
		got := CreateOutput(data, "SP", 0, 0, "")
		want := packBitsReference(data)
		if !bytes.Equal(got, want) {
			t.Fatalf("n=%d packed bits = %08b, want %08b", n, got, want)
		}
	}
}

func TestCreateOutputInvalidFormat(t *testing.T) {
	for _, format := range []string{"", "S", "XX"} {
		if out := CreateOutput([]float64{1}, format, 0, 1, ""); len(out) != 0 {
			t.Fatalf("CreateOutput(%q) len = %d, want 0", format, len(out))
		}
	}
}

func assertRGBAIndexes(t *testing.T, out []byte, colors [][4]byte, wantIndexes []int) {
	t.Helper()
	if len(out) != len(wantIndexes)*4 {
		t.Fatalf("len = %d, want %d", len(out), len(wantIndexes)*4)
	}
	for i, idx := range wantIndexes {
		if got := [4]byte(out[i*4:]); got != colors[idx] {
			t.Fatalf("pixel %d = %v, want %v (palette index %d)", i, got, colors[idx], idx)
		}
	}
}

func packBitsReference(data []float64) []byte {
	out := make([]byte, (len(data)+7)/8)
	for i, v := range data {
		if v > 0 {
			out[i/8] |= 1 << uint(7-(i%8))
		}
	}
	return out
}

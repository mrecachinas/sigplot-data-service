package image

import (
	"testing"
)

// The palettes themselves are checked against SigPlot's in
// sigplot_compat_test.go.
func TestPaletteNames(t *testing.T) {
	ramp := &palettes["Ramp Colormap"][0]
	for name, want := range map[string]*[4]byte{
		"RampColormap": ramp, // the README's spelling
		"ColorWheel":   &palettes["Color Wheel"][0],
		"nonexistent":  ramp,
		"":             ramp,
	} {
		if got := &palette(name)[0]; got != want {
			t.Errorf("palette(%q) is not the expected palette", name)
		}
	}
}

func TestMakeColorPaletteLength(t *testing.T) {
	for _, numColors := range []int{100, 500, 1000} {
		palette := MakeColorPalette(colorMaps["Greyscale"], numColors)
		if len(palette) != numColors {
			t.Errorf("MakeColorPalette returned %d colors, want %d", len(palette), numColors)
		}
	}
}

func TestMakeColorPaletteTwoPointGradient(t *testing.T) {
	palette := MakeColorPalette([]Pixel{
		{Position: 0, Red: 0, Green: 0, Blue: 0},
		{Position: 100, Red: 100, Green: 100, Blue: 100},
	}, 100)

	if first := palette[0]; first != (Pixel{}) {
		t.Errorf("first color = %+v, want black", first)
	}
	for i := 1; i < len(palette); i++ {
		if palette[i].Red < palette[i-1].Red {
			t.Fatalf("palette[%d].Red = %v, darker than the color before it", i, palette[i].Red)
		}
	}
}

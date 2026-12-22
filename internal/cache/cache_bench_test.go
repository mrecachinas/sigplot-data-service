package cache

import (
	"testing"
)

func BenchmarkFileName(b *testing.B) {
	url := "/sds/rdstile/500/500/1/1/3/4/data/some/deep/path/file.tmp?outfmt=RGBA&colormap=Ramp%20Colormap&subsize=1024"
	b.ReportAllocs()
	for b.Loop() {
		FileName(url, "18442b3a5c0f-f4240")
	}
}

func BenchmarkGetDataFromCache(b *testing.B) {
	dir := b.TempDir()
	c := &Cache{Location: dir}
	if err := c.PutItemInCache("sds_a", OutputDir, make([]byte, 1<<20)); err != nil {
		b.Fatal(err)
	}
	b.Run("memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := c.GetDataFromCache("sds_a", OutputDir); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("disk", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := (&Cache{Location: dir}).GetDataFromCache("sds_a", OutputDir); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkPutItemInCache(b *testing.B) {
	c := &Cache{Location: b.TempDir()}
	data := make([]byte, 1<<20)
	b.ReportAllocs()
	for b.Loop() {
		if err := c.PutItemInCache("sds_a", OutputDir, data); err != nil {
			b.Fatal(err)
		}
	}
}

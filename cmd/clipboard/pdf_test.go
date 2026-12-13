package main

import (
	"math"
	"testing"
)

func TestPDFPageNumber(t *testing.T) {
	for _, input := range []string{"0", "-1", "+1", "4", "1.0", "1e0", "999999999999999999999999", ""} {
		if _, ok := pdfPageNumber(input, 3); ok {
			t.Errorf("accepted invalid page %q", input)
		}
	}
	if page, ok := pdfPageNumber(" 003 ", 3); !ok || page != 3 {
		t.Fatalf("got (%d, %t) for the final page", page, ok)
	}
}

func TestPDFPageAt(t *testing.T) {
	ends := []float64{100, 220, 340}
	for _, test := range []struct {
		offset float64
		page   int
	}{{0, 0}, {99, 0}, {100, 1}, {220, 2}, {900, 2}} {
		if page := pdfPageAt(len(ends), test.offset, func(i int) float64 { return ends[i] }); page != test.page {
			t.Errorf("offset %g: got page index %d, want %d", test.offset, page, test.page)
		}
	}
}

func TestPDFRenderScaleBoundsCanvas(t *testing.T) {
	if scale := pdfRenderScale(3000, 1200); scale != 0.5 {
		t.Errorf("wide PDF scale = %g, want 0.5", scale)
	}
	if scale := pdfRenderScale(750, 4800); scale != 0.5 {
		t.Errorf("tall PDF scale = %g, want 0.5", scale)
	}
	for _, width := range []float64{0, -1, math.NaN(), math.Inf(1), 0.0001} {
		if scale := pdfRenderScale(width, 2400); scale != 0 {
			t.Errorf("invalid canvas width %g yielded scale %g", width, scale)
		}
	}
}

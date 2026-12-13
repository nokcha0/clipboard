package main

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

const maxPDFPages = 1000

func pdfPageNumber(input string, count int) (int, bool) {
	input = strings.TrimSpace(input)
	number, err := strconv.Atoi(input)
	return number, err == nil && !strings.HasPrefix(input, "+") && number >= 1 && number <= count
}

func pdfPageAt(count int, offset float64, end func(int) float64) int {
	return min(count-1, sort.Search(count, func(index int) bool { return end(index) > offset }))
}

func pdfRenderScale(width, height float64) float64 {
	scale := math.Min(1500/width, 2400/height)
	if !(scale > 0 && !math.IsInf(scale, 0) && width*scale >= 1 && height*scale >= 1) {
		return 0
	}
	return scale
}

package main

import "testing"

func TestPreviewPixelSizeKeepsSmallImages(t *testing.T) {
	w, h := previewPixelSize(100, 50, 400, 400)
	if w != 100 || h != 50 {
		t.Fatalf("small image grew to %dx%d", w, h)
	}
}

func TestPreviewPixelSizeShrinksLargeImages(t *testing.T) {
	w, h := previewPixelSize(800, 200, 400, 400)
	if w != 400 || h != 100 {
		t.Fatalf("large image = %dx%d, want 400x100", w, h)
	}
}

func TestPreviewPixelSizeUsesTheTighterAxis(t *testing.T) {
	w, h := previewPixelSize(100, 400, 400, 200)
	if w != 50 || h != 200 {
		t.Fatalf("tall image = %dx%d, want 50x200", w, h)
	}
}

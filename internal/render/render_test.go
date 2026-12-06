package render

import (
	"bytes"
	"context"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/stack"
)

func TestCard(t *testing.T) {
	r := New()
	defer r.Close()
	ctx := context.Background()
	if !r.Available(ctx) {
		t.Skip("Chrome is not available")
	}
	tests := []struct {
		example, id string
		phone       bool
		width       int
	}{
		{"calculator", "calculator", false, 1280},
		{"calculator", "calculator", true, 390},
		{"loan-desk", "loan", false, 1280}, // a bound background: its first record
	}
	for _, tc := range tests {
		s, err := stack.Load("../../examples/" + tc.example)
		if err != nil {
			t.Fatal(err)
		}
		data, typ, err := r.Card(ctx, s, tc.id, tc.phone)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.example, tc.id, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if typ != "image/jpeg" || err != nil {
			t.Fatalf("%s/%s: %s, %v", tc.example, tc.id, typ, err)
		}
		if b := img.Bounds(); b.Dx() != tc.width || b.Dy() < 600 || b.Dy() > maxHeight {
			t.Errorf("%s/%s phone=%v: %dx%d", tc.example, tc.id, tc.phone, b.Dx(), b.Dy())
		}
	}
	s, _ := stack.Load("../../examples/calculator")
	if _, _, err := r.Card(ctx, s, "nowhere", false); err == nil || !strings.Contains(err.Error(), `no card or bound background "nowhere"`) {
		t.Errorf("unknown card: %v", err)
	}
}

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// A FileStore starts from the seed, keeps every change in its file, and
// reads them back on reopening, calendar days included.
func TestFileStore(t *testing.T) {
	ctx := context.Background()
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	bg := s.Background("refund-request")
	path := filepath.Join(t.TempDir(), "data", "records.json")

	fs, err := OpenFileStore(s, path)
	if err != nil {
		t.Fatal(err)
	}
	seeded, _ := fs.List(ctx, bg, nil)
	if len(seeded.Elems) == 0 {
		t.Fatal("the store should start from the seed records")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("nothing should be written before a change")
	}
	r, _ := fs.Get(ctx, bg, interp.Number(1))
	r.Set("status", interp.Text("approved"))
	if _, err := fs.Put(ctx, bg, r); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	added := EmptyRecord(bg)
	added.Set("amount", interp.Number(42.5))
	added.Set("createdAt", interp.Date{T: day, DateOnly: true})
	added.Set("customerEmail", interp.Text("new@example.com"))
	stored, err := fs.Put(ctx, bg, added)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.Delete(ctx, bg, interp.Number(2)); err != nil {
		t.Fatal(err)
	}

	again, err := OpenFileStore(s, path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Get(ctx, bg, interp.Number(1)); interp.FormatText(got.Get("status")) != "approved" {
		t.Errorf("status after reopening = %s, want approved", interp.FormatText(got.Get("status")))
	}
	if got, _ := again.Get(ctx, bg, interp.Number(2)); got != nil {
		t.Error("record 2 should stay deleted")
	}
	got, _ := again.Get(ctx, bg, stored.Get("id"))
	if got == nil {
		t.Fatal("the new record is missing after reopening")
	}
	if d, ok := got.Get("createdAt").(interp.Date); !ok || !d.DateOnly || !d.T.Equal(day) {
		t.Errorf("createdAt = %#v, want the calendar day %v", got.Get("createdAt"), day)
	}
	if n := got.Get("amount"); !interp.Equal(n, interp.Number(42.5)) {
		t.Errorf("amount = %v, want 42.5", n)
	}
	all, _ := again.List(ctx, bg, nil)
	if len(all.Elems) != len(seeded.Elems) {
		t.Errorf("%d records after one added and one deleted, want %d", len(all.Elems), len(seeded.Elems))
	}

	// A newer stack that drops a field and adds one: the old one goes, the new one is empty.
	for _, f := range bg.Fields {
		if f.Name == "reason" {
			f.Name = "notes"
		}
	}
	renamed, err := OpenFileStore(s, path)
	if err != nil {
		t.Fatal(err)
	}
	r1, _ := renamed.Get(ctx, bg, interp.Number(1))
	if _, empty := r1.Get("notes").(interp.Empty); !empty || strings.Contains(strings.Join(r1.Keys(), ","), "reason") {
		t.Errorf("after a field change the record has %v", r1.Keys())
	}
}

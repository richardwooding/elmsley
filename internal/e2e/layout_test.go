package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/richardwooding/elmsley/internal/edit"
)

// A row grows to fit long text, so the text pushes the parts below down
// instead of covering them; tables and charts keep the area they are given.
func TestTextGrowsRows(t *testing.T) {
	e := start(t)
	long := strings.Repeat("Bring a large pot of well-salted water to the boil. ", 12)
	e.setUp(
		edit.Op{Op: "addPart", Card: "dashboard", Part: "story", Set: &edit.PartChanges{Kind: ptr("text"), Label: ptr(long), Row: num(11), Span: num(4)}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "beside", Set: &edit.PartChanges{Kind: ptr("text"), Label: ptr("• eggs\n• cheese\n• pepper"), Row: num(11), Col: num(5), Span: num(4)}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "below", Set: &edit.PartChanges{Kind: ptr("button"), Label: ptr("Below"), Row: num(12), Span: num(3)}},
	)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`!!document.querySelector('[data-part="below"] button') && document.querySelectorAll('[data-part="pending"] tbody tr').length > 0`)
	type box struct{ Top, Bottom, Height float64 }
	rect := func(sel string) box {
		t.Helper()
		return eval[box](e, `(() => { const r = document.querySelector('`+sel+`').getBoundingClientRect(); return {Top: r.top, Bottom: r.bottom, Height: r.height} })()`)
	}
	text, below := rect(`[data-part="story"] .text`), rect(`[data-part="below"]`)
	if text.Height < 100 {
		t.Fatalf("the long text is only %vpx tall; the test needs it to overflow a row", text.Height)
	}
	if below.Top < text.Bottom {
		t.Errorf("the button below starts at %v, inside the text (which ends at %v)", below.Top, text.Bottom)
	}
	// Short text beside it starts level with it, at the top of the grown row,
	// and keeps its line breaks: three lines.
	if beside := rect(`[data-part="beside"] .text`); beside.Top-text.Top > 2 || text.Top-beside.Top > 2 || beside.Height < 55 {
		t.Errorf("the list beside is at %v (the long text at %v) and %vpx tall", beside.Top, text.Top, beside.Height)
	}
	// The table spans 8 rows of 52px with 8px gaps: it keeps that, whatever its rows hold.
	if h := rect(`[data-part="pending"]`).Height; h < 470 || h > 474 {
		t.Errorf("the table is %vpx tall, want its 8 rows (472px)", h)
	}
}

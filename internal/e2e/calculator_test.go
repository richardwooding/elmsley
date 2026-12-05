package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// The calculator example works its keys left to right, as a pocket
// calculator does, and hides floating-point noise.
func TestCalculator(t *testing.T) {
	e := startExample(t, "calculator")
	e.run(chromedp.Navigate(e.url + "/#calculator"))
	e.waitFor(`document.querySelector('[data-part="display"] .text')?.textContent === "0"`)
	tests := []struct {
		keys, display, expression string
	}{
		{"1 2 + 3 0 =", "42", "12 + 30 ="},
		{"2 + 3 × 4 =", "20", "5 × 4 ="},
		{". 1 + . 2 =", "0.3", "0.1 + 0.2 ="},
		{"9 ÷ 0 =", "0", "Can't divide by zero"},
		{"5 0 % ±", "-0.5", ""},
		{"7 −", "7", "7 −"},
	}
	for _, tc := range tests {
		e.click("C")
		for _, k := range strings.Fields(tc.keys) {
			e.click(k)
		}
		e.waitFor(`document.querySelector('[data-part="display"] .text')?.textContent === "` + tc.display + `" && (document.querySelector('[data-part="expression"] .text')?.textContent ?? "") === "` + tc.expression + `"`)
	}
}

// On a phone parts stack, but a row of buttons stays a row, filling the
// width in the same proportions (issue #59).
func TestPhoneButtonRows(t *testing.T) {
	type box struct{ Left, Top, Width float64 }
	rect := func(e *env, part string) box {
		t.Helper()
		return eval[box](e, `(() => { const r = document.querySelector('[data-part="`+part+`"]').getBoundingClientRect(); return {Left: r.left, Top: r.top, Width: r.width} })()`)
	}
	near := func(a, b float64) bool { return a-b < 2 && b-a < 2 }

	e := startExample(t, "calculator")
	e.phone()
	e.run(chromedp.Navigate(e.url + "/#calculator"))
	e.waitFor(`document.querySelector('[data-part="display"] .text')?.textContent === "0"`)
	display := rect(e, "display")
	keys := []box{rect(e, "key-7"), rect(e, "key-8"), rect(e, "key-9"), rect(e, "key-times")}
	for i, k := range keys {
		if !near(k.Top, keys[0].Top) {
			t.Errorf("key %d is at %v, not on the row at %v", i, k.Top, keys[0].Top)
		}
		if i > 0 && k.Left <= keys[i-1].Left {
			t.Errorf("key %d is not right of key %d", i, i-1)
		}
	}
	if last := keys[3]; !near(keys[0].Left, display.Left) || !near(last.Left+last.Width, display.Left+display.Width) {
		t.Errorf("the keys span %v to %v; the display %v to %v", keys[0].Left, last.Left+last.Width, display.Left, display.Left+display.Width)
	}
	if zero, point := rect(e, "key-0"), rect(e, "key-point"); zero.Width < 1.8*point.Width {
		t.Errorf("0 is %vpx wide and . %vpx; 0 should be twice as wide", zero.Width, point.Width)
	}
	if rect(e, "key-4").Top <= keys[0].Top {
		t.Error("the 4 5 6 row should be below the 7 8 9 row")
	}

	// A record's Approve and Reject share a row; its fields still stack.
	e = startExample(t, "refunds")
	e.phone()
	e.run(chromedp.Navigate(e.url + "/#refund-request"))
	e.waitText(".title", "Refund Request")
	if a, r := rect(e, "approve"), rect(e, "reject"); !near(a.Top, r.Top) || r.Left <= a.Left {
		t.Errorf("Approve is at %+v and Reject at %+v; they should share a row", a, r)
	}
	if a, s := rect(e, "amount"), rect(e, "status"); s.Top <= a.Top {
		t.Errorf("Amount is at %+v and Status at %+v; fields should stack", a, s)
	}
	small := eval[string](e, `[...document.querySelectorAll(".part-btn")].filter(b => b.offsetParent && b.getBoundingClientRect().height < 44).map(b => b.textContent).join(" | ")`)
	if small != "" {
		t.Errorf("buttons under 44px: %s", small)
	}
}

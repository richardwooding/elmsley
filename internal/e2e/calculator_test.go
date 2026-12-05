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

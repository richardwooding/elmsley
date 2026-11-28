package e2e

import (
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/richardwooding/elmsley/internal/stack"
)

// TestAccessibilityAudit runs axe-core over each screen in both themes and
// fails on any violation. It needs axe-core's axe.min.js, named by
// $ELMSLEY_AXE (e.g. after `npm install axe-core` somewhere).
func TestAccessibilityAudit(t *testing.T) {
	path := os.Getenv("ELMSLEY_AXE")
	if path == "" {
		t.Skip("set ELMSLEY_AXE to axe-core's axe.min.js to run the audit")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"light", "dark"} {
		e := start(t)
		e.colorScheme(scheme)
		audit := func(screen string) {
			t.Helper()
			eval[bool](e, string(src)+";true")
			eval[bool](e, `window.__axe = undefined; axe.run(document, {resultTypes: ["violations"]}).then(r => {
				window.__axe = r.violations.map(v => v.id + ": " + v.help + "\n" + v.nodes.map(n => "    " + n.target.join(" ") + " - " + (n.failureSummary || "").split("\n")[1]).join("\n")).join("\n");
			}); true`)
			e.waitFor(`window.__axe !== undefined`)
			if got := eval[string](e, `window.__axe`); got != "" {
				t.Errorf("%s, %s theme:\n%s", screen, scheme, got)
			}
		}
		e.run(chromedp.Navigate(e.url + "/#dashboard"))
		e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
		audit("dashboard")
		e.run(chromedp.Navigate(e.url + "/#refund-request"))
		e.waitText(".position", "1 of 4")
		audit("record")
		e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
		e.waitText(".topbar-actions button:last-child", "Done")
		e.run(chromedp.Click(css(`[data-part="refresh"] .edit-overlay`)))
		audit("edit mode, part selected")
		e.click("← Card")
		audit("edit mode, card")
		e.click("Card script")
		e.waitFor(`!!document.querySelector("dialog[open] .code-hl")`)
		audit("script editor")
	}
}

func TestKeyboard(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitText(".title", "Dashboard")

	// The first Tab reaches a skip link to the card.
	e.run(chromedp.KeyEvent(kb.Tab))
	if got := eval[string](e, `document.activeElement.textContent`); got != "Skip to card" {
		t.Errorf("first Tab stop = %q", got)
	}

	// Moving to another card is announced.
	e.click("Refund Request")
	e.waitFor(`document.querySelector('.sr-only[role="status"]').textContent === "Refund Request, 1 of 4"`)

	// In edit mode Tab moves between parts, not into their controls; a
	// focused part is selected and the arrow keys move it.
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`!!document.querySelector('[data-part="refresh"] .edit-overlay')`)
	if !eval[bool](e, `!!document.querySelector('[data-part="refresh"] .part-btn').closest("[inert]")`) {
		t.Error("a part's own controls should be inert in edit mode")
	}
	e.run(chromedp.Focus(css(`[data-part="title"] .edit-overlay`)), chromedp.KeyEvent(kb.Tab))
	if got := eval[string](e, `document.activeElement.className + " " + document.activeElement.closest("[data-part]")?.dataset.part`); !strings.HasPrefix(got, "edit-overlay ") || strings.HasSuffix(got, " title") {
		t.Errorf("Tab from a part went to %q", got)
	}
	e.run(chromedp.Focus(css(`[data-part="refresh"] .edit-overlay`)))
	e.waitFor(`document.querySelector('[data-part="refresh"] .edit-overlay').getAttribute("aria-pressed") === "true"`)
	if got := eval[string](e, `document.querySelector('[data-part="refresh"] .edit-overlay').getAttribute("aria-label")`); got != `button "Refresh": row 10, column 11, 2 wide, 1 high` {
		t.Errorf("part label = %q", got)
	}
	e.run(chromedp.KeyEvent(kb.ArrowLeft))
	e.eventually("the part moved left", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "refresh").Col == 10 })

	// Leaving edit mode gives the controls back.
	e.click("Done")
	e.waitFor(`!document.querySelector('[data-part="refresh"] .part-btn').closest("[inert]")`)
}

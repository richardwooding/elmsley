package e2e

import (
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/richardwooding/elmsley/internal/edit"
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
		e.setUp(showcase()...)
		// Audio and video, with a poster and captions.
		writeMedia(t, e.dir)
		e.setUp(
			edit.Op{Op: "addPart", Card: "dashboard", Part: "chime", Set: &edit.PartChanges{Kind: ptr("audio"), Label: ptr("Chime"), Row: num(21), Span: num(6), Props: map[string]any{"src": "assets/chime.wav"}}},
			edit.Op{Op: "addPart", Card: "dashboard", Part: "intro", Set: &edit.PartChanges{Kind: ptr("video"), Label: ptr("Introduction"), Row: num(22), Span: num(6), Height: num(4),
				Props: map[string]any{"src": "https://127.0.0.1:1/intro.mp4", "poster": "assets/poster.svg", "captions": "assets/intro.vtt"}}},
		)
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
		e.run(chromedp.KeyEvent("?"))
		e.waitFor(`!!document.querySelector("dialog[open] .keys")`)
		audit("keyboard shortcuts")
		e.run(chromedp.KeyEvent(kb.Escape))
		e.run(chromedp.KeyEvent("k", chromedp.KeyModifiers(chromedp.ModifierCtrl)))
		e.waitFor(`document.activeElement === document.querySelector("dialog[open] input")`)
		e.run(chromedp.KeyEvent("ada"))
		e.waitFor(`document.querySelectorAll("dialog[open] .goto-result").length > 0`)
		audit("go to, with results")
		e.run(chromedp.KeyEvent(kb.Escape))
		e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
		e.waitText(".topbar-actions button:last-child", "Done")
		e.run(chromedp.Click(css(`[data-part="refresh"] .edit-overlay`)))
		audit("edit mode, part selected")
		e.click("← Card")
		audit("edit mode, card")
		e.click("Card script")
		e.waitFor(`!!document.querySelector("dialog[open] .code-hl")`)
		audit("script editor")
		// A phone's screen: the cards in a menu, parts in one column.
		e.phone()
		e.run(chromedp.Navigate(e.url + "/#dashboard"))
		e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
		audit("phone, dashboard")
		e.run(chromedp.Click(css(".nav-menu > summary")))
		e.waitFor(`document.querySelector(".nav-menu").open`)
		audit("phone, menu open")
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

// showcase adds to the dashboard one of each look a part can have (button
// and text tones, a picture, a chart of two series), for audits and
// screenshots.
func showcase() []edit.Op {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	add := func(id, kind, label string, row, col, span, height int, props map[string]any) edit.Op {
		return edit.Op{Op: "addPart", Card: "dashboard", Part: id, Set: &edit.PartChanges{Kind: str(kind), Label: str(label), Row: num(row), Col: num(col), Span: num(span), Height: num(height), Props: props}}
	}
	return []edit.Op{
		add("save-all", "button", "Save all", 11, 1, 3, 1, map[string]any{"tone": "primary"}),
		add("purge", "button", "Delete everything", 11, 4, 3, 1, map[string]any{"tone": "danger"}),
		add("t-info", "text", "Refunds are reviewed daily.", 12, 1, 6, 1, map[string]any{"tone": "info"}),
		add("t-success", "text", "All payments went through.", 12, 7, 6, 1, map[string]any{"tone": "success"}),
		add("t-warning", "text", "Two refunds are over 500.", 13, 1, 6, 1, map[string]any{"tone": "warning"}),
		add("t-danger", "text", "The payment service is down.", 13, 7, 6, 1, map[string]any{"tone": "danger"}),
		add("pic", "image", "A picture", 14, 1, 4, 2, map[string]any{"src": "https://127.0.0.1:1/none.png", "alt": "Nothing"}),
		// The dashboard's chart, whose script fills it, as two series.
		{Op: "updatePart", Card: "dashboard", Part: "pending-amounts", Set: &edit.PartChanges{Props: map[string]any{"type": "bar", "x": "customerEmail", "y": []any{"amount", "customerId"}}}},
	}
}

func ptr(s string) *string { return &s }
func num(n int) *int       { return &n }

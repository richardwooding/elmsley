package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/richardwooding/elmsley/internal/stack"
)

// While the AI works the canvas shows its working copy: a banner, the new
// part lit as it appears, the card not usable; Discard returns to the stack.
func TestAIPreviewCanvas(t *testing.T) {
	e := start(t,
		message("tool_use", toolUse("t1", "edit", map[string]any{"op": map[string]any{
			"op": "addPart", "card": "dashboard", "part": "export",
			"set": map[string]any{"kind": "button", "label": "Export", "row": 11, "col": 1, "span": 2},
		}})),
		message("end_turn", map[string]any{"type": "text", "text": "Added an Export button."}),
	)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitFor(`!!document.querySelector(".ai-input")`)
	// Remember every part that is lit as it is built.
	eval[bool](e, `(() => {
		window.lit = [];
		new MutationObserver((ms) => { for (const m of ms) if (m.target.classList?.contains("just-built")) window.lit.push(m.target.dataset.part); })
			.observe(document.querySelector(".grid"), { subtree: true, attributes: true, attributeFilter: ["class"] });
		return true })()`)

	e.run(chromedp.SendKeys(css(`.ai-input`), "Add an export button"))
	e.click("Ask")
	e.waitText(".ai-summary", "Added an Export button.")
	e.waitFor(`!document.querySelector(".preview-banner").hidden && !!document.querySelector('[data-part="export"]')`)
	if !eval[bool](e, `document.querySelector(".grid").inert && document.body.classList.contains("previewing")`) {
		t.Error("the preview's card should not be usable")
	}
	if !eval[bool](e, `window.lit.includes("export")`) {
		t.Error("the new part should be lit as it appears")
	}
	if eval[bool](e, `!!document.querySelector('[data-part="export"] .edit-overlay')`) {
		t.Error("the preview has no edit overlays")
	}
	if s, _ := stack.Load(e.dir); part(s.Card("dashboard").Parts, "export") != nil {
		t.Fatal("the preview must not save anything")
	}

	e.click("Discard")
	e.waitFor(`document.querySelector(".preview-banner").hidden && !document.querySelector('[data-part="export"]') && !document.querySelector(".grid").inert`)
	e.waitFor(`!!document.querySelector('[data-part="refresh"] .edit-overlay')`)
}

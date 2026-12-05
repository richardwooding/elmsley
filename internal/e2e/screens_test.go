package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/richardwooding/elmsley/internal/stack"
)

// TestScreenshots takes a picture of every card of every example, in both
// themes and on a phone, and of a game of Ballast & Bounty in progress, into
// $ELMSLEY_SCREENSHOTS. CI keeps them with each run, so a person can look
// over any change to the UI as people will see it: tests and audits check
// much, but not whether a screen makes sense.
func TestScreenshots(t *testing.T) {
	out := os.Getenv("ELMSLEY_SCREENSHOTS")
	if out == "" {
		t.Skip("set ELMSLEY_SCREENSHOTS to a directory to take screenshots")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	shoot := func(e *env, name string) {
		t.Helper()
		time.Sleep(300 * time.Millisecond) // charts draw after layout
		png, err := chromedp.Run(e.ctx, chromedp.FullScreenshot(90))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, name+".png"), png, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	theme := func(e *env, t string) {
		eval[bool](e, `(() => { const s = document.querySelector(".theme-pick"); s.value = "`+t+`"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	}

	for _, example := range []string{"refunds", "loan-desk", "ballast-and-bounty", "calculator"} {
		e := startExample(t, example)
		s, err := stack.Load(e.dir)
		if err != nil {
			t.Fatal(err)
		}
		// Every card, and the first record of every bound background.
		type place struct{ id, title string }
		var places []place
		for _, c := range s.Cards {
			places = append(places, place{c.ID, c.Name})
		}
		for _, b := range s.Backgrounds {
			if b.IsBound() {
				places = append(places, place{b.ID, b.Name})
			}
		}
		visit := func(p place) {
			t.Helper()
			e.run(chromedp.Navigate(e.url + "/#" + p.id))
			e.waitFor(`document.querySelector(".title")?.textContent === "` + p.title + `" && !document.querySelector(".skeleton")`)
		}
		e.run(chromedp.Navigate(e.url + "/"))
		e.waitFor(`!!document.querySelector(".theme-pick")`)
		for _, th := range []string{"light", "dark"} {
			theme(e, th)
			for _, p := range places {
				visit(p)
				shoot(e, example+"-"+p.id+"-"+th)
			}
		}
		theme(e, "light")
		e.phone()
		for _, p := range places {
			visit(p)
			shoot(e, example+"-"+p.id+"-phone")
		}
	}

	// A game in progress: started, some cargo bought, under way.
	e := startExample(t, "ballast-and-bounty")
	e.run(chromedp.Navigate(e.url + "/#bridge"))
	e.waitFor(`document.querySelector(".title")?.textContent === "The Bridge"`)
	e.click("New game")
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-input")`)
	e.run(chromedp.SendKeys(css(`dialog[open] .dialog-input`), "Ada"))
	e.click("OK")
	e.waitFor(`!!document.querySelector('[data-part="day"]') && document.querySelector('[data-part="day"] .text')?.textContent.startsWith("Day 1")`)
	e.click("Buy Cloud tea")
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-input")`)
	e.run(chromedp.SendKeys(css(`dialog[open] .dialog-input`), "5"))
	e.click("OK")
	e.waitFor(`document.querySelector('[data-part="hold"] .text')?.textContent === "Hold 5 of 20"`)
	shoot(e, "ballast-and-bounty-game-docked")

	// The calculator part-way through a sum.
	e = startExample(t, "calculator")
	e.run(chromedp.Navigate(e.url + "/#calculator"))
	e.waitFor(`document.querySelector('[data-part="display"] .text')?.textContent === "0"`)
	for _, k := range []string{"1", "2", "×", "3", "+"} {
		e.click(k)
	}
	e.waitFor(`document.querySelector('[data-part="expression"] .text')?.textContent === "36 +"`)
	shoot(e, "calculator-in-use")
}

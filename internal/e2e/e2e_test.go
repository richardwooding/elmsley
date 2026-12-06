// Package e2e drives the web client in headless Chrome against a real
// server, covering what the Go protocol tests cannot: the browser code in
// web/src. The tests skip when Chrome is not installed.
package e2e

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/richardwooding/elmsley/internal/ai"
	"github.com/richardwooding/elmsley/internal/ai/aitest"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/web"
)

// env is a running server and a browser pointed at it.
type env struct {
	t   *testing.T
	ctx context.Context
	url string
	dir string // the stack's directory, a copy of examples/refunds
	ed  *edit.Editor
	srv *server.Server
}

// start serves a copy of the refunds example (editable, with an AI client
// answering from replies) and opens headless Chrome.
func start(t *testing.T, replies ...string) *env {
	t.Helper()
	return startExample(t, "refunds", replies...)
}

// startExample is start for any of the examples.
func startExample(t *testing.T, example string, replies ...string) *env {
	t.Helper()
	dir := copyExample(t, example)
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		t.Fatal(err)
	}
	ed := edit.NewEditor(dir, rt)
	api := &fakeAPI{replies: replies}
	apiServer := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(apiServer.Close)

	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
		User: func(*http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text("Ada")).Set("role", interp.Text("manager"))
		},
		Editor:  ed,
		AI:      ai.New(ai.Config{APIKey: "test", BaseURL: apiServer.URL}),
		Players: fakePlayers(t),
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(1400, 1000))
	if os.Getenv("CI") != "" {
		// CI runners (Ubuntu 24.04) block the user namespaces Chrome's
		// sandbox needs; the tests load only their own local pages.
		opts = append(opts, chromedp.NoSandbox)
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	ctx, cancelTimeout := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(func() { cancelTimeout(); cancelCtx(); cancelAlloc() })

	if err := chromedp.Do(ctx, chromedp.Navigate("about:blank")); err != nil {
		if strings.Contains(err.Error(), "executable file not found") || strings.Contains(err.Error(), "no such file") {
			t.Skipf("Chrome is not available: %v", err)
		}
		t.Fatal(err)
	}
	// A background tab gets no focus events unless they are emulated.
	if _, err := chromedp.Call(ctx, emulation.SetFocusEmulationEnabled, emulation.SetFocusEmulationEnabledParams{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// Accept window.confirm dialogs (deleting a part or record asks first).
	dialogs := chromedp.Events(ctx, page.JavascriptDialogOpening)
	go func() {
		for _, err := range dialogs {
			if err != nil {
				return
			}
			chromedp.Call(ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: true})
		}
	}()
	return &env{t: t, ctx: ctx, url: ts.URL, dir: dir, ed: ed, srv: srv}
}

func copyExample(t *testing.T, example string) string {
	t.Helper()
	src := "../../examples/" + example
	dir := t.TempDir()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		return os.WriteFile(filepath.Join(dir, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func (e *env) run(actions ...chromedp.Action[chromedp.Void]) {
	e.t.Helper()
	if err := chromedp.Do(e.ctx, actions...); err != nil {
		e.t.Fatal(err)
	}
}

// waitFor polls a JavaScript condition until it is true. Right after a
// navigation the poll can land on the old page's execution context, which
// then goes away; that is retried.
func (e *env) waitFor(cond string) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := chromedp.Run(e.ctx, chromedp.Poll[bool](cond, chromedp.WithPollingTimeout(time.Until(deadline))))
		if err == nil {
			return
		}
		if !strings.Contains(err.Error(), "Cannot find context") || time.Now().After(deadline) {
			e.t.Fatalf("waiting for %s: %v", cond, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// eval evaluates JavaScript in the page and returns its result.
func eval[T any](e *env, js string) T {
	e.t.Helper()
	v, err := chromedp.Run(e.ctx, chromedp.Evaluate[T](js))
	if err != nil {
		e.t.Fatalf("evaluating %s: %v", js, err)
	}
	return v
}

func (e *env) text(sel string) string {
	e.t.Helper()
	s, err := chromedp.Run(e.ctx, chromedp.Text(chromedp.CSS(sel)))
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.TrimSpace(s)
}

func css(sel string) chromedp.CSS { return chromedp.CSS(sel) }

// waitText waits for an element's text to equal want.
func (e *env) waitText(sel, want string) {
	e.t.Helper()
	b, _ := json.Marshal(want)
	e.waitFor(fmt.Sprintf(`document.querySelector(%q)?.textContent.trim() === %s`, sel, b))
}

// click clicks the first button whose text is label.
func (e *env) click(label string) {
	e.t.Helper()
	b, _ := json.Marshal(label)
	ok := eval[bool](e, fmt.Sprintf(`(() => { const b = [...document.querySelectorAll("button")].find(b => b.textContent.trim() === %s && !b.disabled); if (b) b.click(); return !!b })()`, b))
	if !ok {
		e.t.Fatalf("no enabled button %q", label)
	}
}

// typeInto replaces a field's text as a person would: focus it, select all,
// type, then move focus away (which fires "change").
func (e *env) typeInto(sel, text string) {
	e.t.Helper()
	ok := eval[bool](e, fmt.Sprintf(`(() => { const el = document.querySelector(%q); if (!el) return false; el.focus(); el.select(); return document.activeElement === el })()`, sel))
	if !ok {
		e.t.Fatalf("cannot focus %s", sel)
	}
	e.run(chromedp.KeyEvent(text), chromedp.KeyEvent(kb.Tab))
}

// eventually waits for a condition on the stack's files.
func (e *env) eventually(what string, cond func(*stack.Stack) bool) *stack.Stack {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := stack.Load(e.dir)
		if err == nil && cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %s (load error: %v)", what, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func part(parts []*stack.Part, id string) *stack.Part {
	for _, p := range parts {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// drag scrolls sel into the middle of the window, presses the mouse at its
// centre, moves by (dx, dy) in steps, and releases, as a person dragging would.
func (e *env) drag(sel string, dx, dy float64) {
	e.t.Helper()
	at := eval[[]float64](e, fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		el.scrollIntoView({block: "center", inline: "center"});
		const r = el.getBoundingClientRect();
		return [r.x + r.width / 2, r.y + r.height / 2];
	})()`, sel))
	x, y := at[0], at[1]
	buttons := func(n int64) chromedp.MouseOption { return func(p *input.DispatchMouseEventParams) { p.Buttons = n } }
	actions := []chromedp.Action[chromedp.Void]{chromedp.MouseEvent(chromedp.MousePressed, x, y, chromedp.ButtonLeft, buttons(1), chromedp.ClickCount(1))}
	for i := 1; i <= 10; i++ {
		f := float64(i) / 10
		actions = append(actions, chromedp.MouseEvent(chromedp.MouseMoved, x+dx*f, y+dy*f, chromedp.ButtonLeft, buttons(1)))
	}
	actions = append(actions, chromedp.MouseEvent(chromedp.MouseReleased, x+dx, y+dy, chromedp.ButtonLeft, buttons(0), chromedp.ClickCount(1)))
	e.run(actions...)
}

// gridSteps returns the distance between grid columns and rows, in pixels.
func (e *env) gridSteps() (float64, float64) {
	e.t.Helper()
	steps := eval[[]float64](e, `(() => {
		const g = [...document.querySelectorAll(".guide")].sort((a, b) => a.getBoundingClientRect().x - b.getBoundingClientRect().x);
		const cs = getComputedStyle(document.querySelector(".grid"));
		return [g[1].getBoundingClientRect().x - g[0].getBoundingClientRect().x, parseFloat(cs.getPropertyValue("--row")) + parseFloat(cs.rowGap)];
	})()`)
	return steps[0], steps[1]
}

// ---------------------------------------------------------------------------
// Browse mode

func TestBrowse(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url))

	// The dashboard's openCard script fills the table with pending refunds.
	e.waitText(".title", "Dashboard")
	e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
	if got := e.text(".stack-name"); got != "Refunds" {
		t.Errorf("stack name = %q", got)
	}

	// Navigate to the records and page through them.
	e.click("Refund Request")
	e.waitText(".title", "Refund Request")
	e.waitText(".position", "1 of 4")
	e.run(chromedp.Click(css(`button[aria-label="Next"]`)))
	e.waitText(".position", "2 of 4")
	e.run(chromedp.KeyEvent(kb.ArrowLeft))
	e.waitText(".position", "1 of 4")
	// The address names the record, so it can be shared.
	hash := eval[string](e, `location.hash`)
	if hash != "#refund-request/1" {
		t.Errorf("hash = %q", hash)
	}

	// Edit a field: the record becomes dirty; Revert undoes it.
	e.typeInto(`#part-reason`, "Edited in the browser")
	e.waitFor(`!document.querySelector(".pill").hidden`)
	e.click("Revert")
	e.waitFor(`document.querySelector(".pill").hidden && document.querySelector("#part-reason").value === "Arrived damaged."`)

	// A script asks a question in a dialog and reports back in a toast.
	e.click("Reject")
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-input")`)
	e.run(chromedp.SendKeys(css(`dialog[open] .dialog-input`), "Customer withdrew it"))
	e.click("OK")
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent === "Refund rejected")`)
	e.waitFor(`document.querySelector("#part-status").value === "rejected"`)

	// A deep link opens that card directly.
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitText(".title", "Dashboard")

	// Clicking a pending refund opens it; so does Enter on a focused row.
	// (Refund 1 was rejected above, leaving refunds 4 and 2.)
	rows := `[data-part="pending"] tbody tr`
	e.waitFor(`document.querySelectorAll('` + rows + `.row-click').length === 2`)
	e.run(chromedp.Click(css(rows + `:nth-child(2)`)))
	e.waitText(".title", "Refund Request")
	e.waitText(".position", "2 of 4")
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelectorAll('` + rows + `.row-click').length === 2`)
	e.run(chromedp.Focus(css(rows+`:nth-child(1)`)), chromedp.KeyEvent(kb.Enter))
	e.waitText(".position", "4 of 4")
}

// ---------------------------------------------------------------------------
// Edit mode

func TestEditMode(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`!document.querySelector(".inspector").hidden && document.querySelectorAll(".guide").length === 12`)

	// Add a button from the palette; it is saved and selected.
	e.click("button")
	s := e.eventually("the new button on disk", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button") != nil })
	p := part(s.Card("dashboard").Parts, "button")
	if p.Label != "Button" || p.Row != 11 {
		t.Errorf("new part = %+v", p)
	}
	e.waitFor(`document.querySelector('[data-part="button"]')?.classList.contains("selected")`)

	// Arrow keys move the selected part; Shift+arrows resize it.
	e.run(chromedp.KeyEvent(kb.ArrowRight))
	e.eventually("the part moved right", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button").Col == 2 })
	e.run(chromedp.KeyEvent(kb.ArrowRight, chromedp.KeyModifiers(chromedp.ModifierShift)))
	e.eventually("the part widened", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button").Span == 2 })

	// Dragging moves it; dragging the corner resizes it.
	e.waitFor(`document.querySelector('[data-part="button"]').style.gridColumn === "2 / span 2"`)
	stepX, stepY := e.gridSteps()
	e.drag(`[data-part="button"] .edit-overlay`, 3*stepX, stepY)
	e.eventually("the part dragged", func(s *stack.Stack) bool {
		p := part(s.Card("dashboard").Parts, "button")
		return p.Col == 5 && p.Row == 12
	})
	e.waitFor(`document.querySelector('[data-part="button"]').style.gridColumn === "5 / span 2"`)
	e.drag(`[data-part="button"] .resize-handle`, 2*stepX, stepY)
	e.eventually("the part resized", func(s *stack.Stack) bool {
		p := part(s.Card("dashboard").Parts, "button")
		return p.Span == 4 && p.Height == 2
	})

	// The inspector changes the label.
	e.waitFor(`!!document.querySelector(".inspector .insp-row input")`)
	e.typeInto(`.inspector .insp-row input`, "Export")
	e.eventually("the new label", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button").Label == "Export" })
	e.waitFor(`document.querySelector('[data-part="button"] .part-btn').textContent === "Export"`)

	// Delete removes it (after confirming).
	e.run(chromedp.Click(css(`[data-part="button"] .edit-overlay`)), chromedp.KeyEvent(kb.Delete))
	e.confirm("Delete part")
	e.eventually("the part deleted", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button") == nil })
	e.waitFor(`!document.querySelector('[data-part="button"]')`)

	// Done leaves edit mode.
	e.click("Done")
	e.waitText(".topbar-actions button:last-child", "Edit")
	e.waitFor(`document.querySelector(".inspector").hidden && document.querySelectorAll(".guide").length === 0`)
}

func TestChart(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))

	// The dashboard's refresh script gives the chart the pending refunds.
	chart := `[data-part="pending-amounts"]`
	e.waitFor(`document.querySelectorAll('` + chart + ` .chart-bar').length === 3`)
	if got := eval[string](e, `document.querySelector('`+chart+` svg').getAttribute("aria-label")`); got != "Pending amounts: Amount by Customer email, 3 values" {
		t.Errorf("aria-label = %q", got)
	}
	e.colorScheme("light")
	e.screenshot(chart, "chart-light")
	e.colorScheme("dark")
	e.screenshot(chart, "chart-dark")

	// Focusing a bar shows its tooltip.
	e.run(chromedp.Focus(css(chart + ` .chart-mark`)))
	e.waitFor(`!document.querySelector('` + chart + ` .chart-tip').hidden`)
	if got := e.text(chart + ` .chart-tip strong`); got == "" {
		t.Error("tooltip shows no value")
	}

	// The table view lists the same values.
	e.run(chromedp.Click(css(chart + ` .chart-toggle`)))
	e.waitFor(`document.querySelectorAll('` + chart + ` .chart-table tbody tr').length === 3`)
	e.run(chromedp.Click(css(chart + ` .chart-toggle`)))
	e.waitFor(`document.querySelectorAll('` + chart + ` .chart-bar').length === 3`)

	// In edit mode, the inspector switches it to a line chart.
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.run(chromedp.Click(css(chart + ` .edit-overlay`)))
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-row span")].some(s => s.textContent === "Chart type")`)
	eval[bool](e, `(() => {
		const row = [...document.querySelectorAll(".inspector .insp-row")].find(r => r.querySelector("span").textContent === "Chart type");
		const s = row.querySelector("select");
		s.value = "line";
		s.dispatchEvent(new Event("change"));
		return true;
	})()`)
	e.eventually("the line chart on disk", func(s *stack.Stack) bool {
		return part(s.Card("dashboard").Parts, "pending-amounts").Props["type"] == "line"
	})
	e.waitFor(`!!document.querySelector('` + chart + ` .chart-line')`)
	e.screenshot(chart, "chart-line")
}

func TestEmbed(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<!doctype html><title>Status</title><p>All systems normal</p>")
	}))
	t.Cleanup(page.Close)
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")

	// Add an embed from the palette and give it an address.
	e.click("embed")
	e.eventually("the new embed on disk", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "embed") != nil })
	e.waitFor(`!!document.querySelector('.inspector input[type="url"]')`)
	e.typeInto(`.inspector input[type="url"]`, page.URL)
	e.eventually("the address on disk", func(s *stack.Stack) bool {
		return part(s.Card("dashboard").Parts, "embed").Props["url"] == page.URL
	})

	// The page shows in a sandboxed frame that cannot reach Elmsley's page.
	frame := `[data-part="embed"] iframe`
	e.waitFor(`document.querySelector('` + frame + `')?.getAttribute("src") === "` + page.URL + `"`)
	if got := eval[string](e, `document.querySelector('`+frame+`').getAttribute("sandbox")`); got != "allow-scripts allow-forms allow-popups" {
		t.Errorf("sandbox = %q", got)
	}

	// An address that is not http(s) is refused and nothing changes.
	e.typeInto(`.inspector input[type="url"]`, "javascript:alert(1)")
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent.includes("http"))`)
	if s, _ := stack.Load(e.dir); part(s.Card("dashboard").Parts, "embed").Props["url"] != page.URL {
		t.Error("a javascript: address was saved")
	}
}

// colorScheme makes the page see prefers-color-scheme as scheme.
func (e *env) colorScheme(scheme string) {
	e.t.Helper()
	if _, err := chromedp.Call(e.ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
		Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}},
	}); err != nil {
		e.t.Fatal(err)
	}
}

// screenshot saves an element's picture to $ELMSLEY_E2E_SCREENSHOTS/name.png
// when that is set, for looking at the result.
func (e *env) screenshot(sel, name string) {
	e.t.Helper()
	dir := os.Getenv("ELMSLEY_E2E_SCREENSHOTS")
	if dir == "" {
		return
	}
	png, err := chromedp.Run(e.ctx, chromedp.Screenshot(css(sel)))
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), png, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func TestUndo(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`document.querySelector(".topbar-actions button").disabled`)

	// Add a button, then undo it from the keyboard.
	e.click("button")
	e.eventually("the new button on disk", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button") != nil })
	e.waitFor(`document.querySelector(".topbar-actions button").title.startsWith('Undo: Add button "Button"')`)
	e.run(chromedp.KeyEvent("z", chromedp.KeyModifiers(chromedp.ModifierCtrl)))
	e.eventually("the button undone", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button") == nil })
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent === 'Undid: Add button "Button" to card dashboard')`)
	e.waitFor(`!document.querySelector('[data-part="button"]')`)

	// Redo puts it back.
	e.click("Redo")
	e.eventually("the button redone", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "button") != nil })
	e.waitFor(`!!document.querySelector('[data-part="button"]')`)
	e.waitFor(`document.querySelectorAll(".topbar-actions button")[1].disabled`)
}

func TestSchemaEditing(t *testing.T) {
	e := start(t)
	// A slow page makes the inspector rebuild while the next box is being
	// typed into, which once committed half-typed names (as on CI).
	if _, err := chromedp.Call(e.ctx, emulation.SetCPUThrottlingRate, emulation.SetCPUThrottlingRateParams{Rate: 6}); err != nil {
		t.Fatal(err)
	}
	e.run(chromedp.Navigate(e.url + "/?edit#refund-request"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-sub")].some(h => h.textContent === "Fields (10)")`)

	// Add a field (named in a dialog); it opens, ready to set up.
	e.click("Add field")
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-input")`)
	e.run(chromedp.SendKeys(css(`dialog[open] .dialog-input`), "note"))
	e.click("OK")
	e.eventually("the new field", func(s *stack.Stack) bool { return s.Background("refund-request").Field("note") != nil })
	e.waitFor(`document.querySelector(".inspector details.field-item[open] .field-name")?.textContent === "note"`)

	// Give it a label, then rename it.
	label := `.inspector details.field-item[open] .insp-row:nth-of-type(2) input`
	e.typeInto(label, "Internal note")
	e.eventually("the label", func(s *stack.Stack) bool {
		return s.Background("refund-request").Field("note").Label == "Internal note"
	})
	e.typeInto(`.inspector details.field-item[open] .insp-row:nth-of-type(1) input`, "memo")
	e.eventually("the rename", func(s *stack.Stack) bool { return s.Background("refund-request").Field("memo") != nil })

	// Delete it (after confirming).
	e.waitFor(`[...document.querySelectorAll(".inspector details.field-item .field-name")].some(n => n.textContent === "memo")`)
	eval[bool](e, `(() => { const d = [...document.querySelectorAll(".inspector details.field-item")].find(d => d.querySelector(".field-name").textContent === "memo"); d.open = true; return true })()`)
	e.waitFor(`[...document.querySelectorAll(".inspector details.field-item[open] button")].some(b => b.textContent === "Delete field")`)
	eval[bool](e, `(() => { [...document.querySelectorAll(".inspector details.field-item[open] button")].find(b => b.textContent === "Delete field").click(); return true })()`)
	e.confirm("Delete field")
	e.eventually("the field deleted", func(s *stack.Stack) bool { return s.Background("refund-request").Field("memo") == nil })

	// Add a data source.
	e.typeInto(`.inspector .source-add input`, "crm")
	// Choose as a person would, so the change event fires.
	eval[bool](e, `(() => { const s = document.querySelector(".inspector .source-add select"); s.value = "rest"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	eval[bool](e, `(() => { [...document.querySelectorAll(".inspector .source-add button")][0].click(); return true })()`)
	e.eventually("the new source", func(s *stack.Stack) bool { return s.Sources["crm"] != nil && s.Sources["crm"].Kind == "rest" })
}

// The inspector shows and sets what agents get over MCP (issue #22).
func TestAgentsEditing(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-sub")].some(h => h.textContent === "AI agents (MCP)")`)
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-warn")].some(p => p.textContent === "Agents can read, create, change and delete records and press 2 buttons, acting as the user they connect as.")`)

	// Record access, from the card's panel.
	eval[bool](e, `(() => { const s = [...document.querySelectorAll(".inspector .insp-row")].find(r => r.textContent.startsWith("Records")).querySelector("select"); s.value = "read"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	e.eventually("records: read", func(s *stack.Stack) bool { return s.MCPRecords() == stack.RecordsRead })

	// A button's panel lets agents press it.
	e.run(chromedp.Click(css(`[data-part="refresh"] .edit-overlay`)))
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-check")].some(l => l.textContent === "Agents may press this (MCP)")`)
	eval[bool](e, `(() => { [...document.querySelectorAll(".inspector .insp-check")].find(l => l.textContent === "Agents may press this (MCP)").querySelector("input").click(); return true })()`)
	e.eventually("refresh listed", func(s *stack.Stack) bool { return slices.Contains(s.MCP.Actions, "refresh") })
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-check")].find(l => l.textContent === "Agents may press this (MCP)").querySelector("input").checked`)

	// The card's panel lists it, and removes it.
	e.click("← Card")
	e.waitFor(`!!document.querySelector('.inspector [data-key="action:refresh"]')`)
	e.run(chromedp.Click(css(`.inspector [data-key="action:refresh"]`)))
	e.eventually("refresh removed", func(s *stack.Stack) bool { return !slices.Contains(s.MCP.Actions, "refresh") })
}

// Email templates are written in the editor (issue #20).
func TestEmailTemplates(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#refund-request"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-sub")].some(h => h.textContent === "Email templates")`)

	e.click("New template")
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-input")`)
	e.run(chromedp.SendKeys(css(`dialog[open] .dialog-input`), "approved"))
	e.click("OK")
	e.waitFor(`!!document.querySelector("dialog[open] .email-body")`)
	// It starts filled from the background on screen.
	if got := eval[string](e, `document.querySelector("dialog[open] select").value`); got != "refund-request" {
		t.Errorf("filled from = %q", got)
	}
	e.run(
		chromedp.SendKeys(css(`dialog[open] input[aria-label="Subject"]`), "Refund for order {{orderId}}"),
		chromedp.SendKeys(css(`dialog[open] .email-body`), "We refunded {{amount}}."),
	)
	e.click("Save")
	got := e.eventually("the template on disk", func(s *stack.Stack) bool { return s.Email("approved") != nil })
	if m := got.Email("approved"); m.Background != "refund-request" || m.Subject != "Refund for order {{orderId}}" || m.Body != "We refunded {{amount}}." {
		t.Errorf("template = %+v", m)
	}

	// It is listed, and opens again for editing.
	e.waitFor(`!!document.querySelector('.inspector [data-key="email:approved"]')`)
	e.run(chromedp.Click(css(`.inspector [data-key="email:approved"]`)))
	e.waitFor(`document.querySelector("dialog[open] .email-body")?.value === "We refunded {{amount}}."`)
	e.run(chromedp.Click(css(`dialog[open] .btn-danger`)))
	e.confirm("Delete template")
	e.eventually("the template deleted", func(s *stack.Stack) bool { return s.Email("approved") == nil })
}

// confirm presses the confirming button of the dialog asking before a
// destructive action, checking what it says it will do.
func (e *env) confirm(okLabel string) {
	e.t.Helper()
	e.waitFor(`[...document.querySelectorAll("dialog[open] .btn-danger-fill")].some(b => b.textContent === "` + okLabel + `")`)
	eval[bool](e, `(() => { [...document.querySelectorAll("dialog[open] .btn-danger-fill")].find(b => b.textContent === "`+okLabel+`").click(); return true })()`)
}

// setUp applies edits to the stack before the page loads.
func (e *env) setUp(ops ...edit.Op) {
	e.t.Helper()
	if err := e.ed.Lock("setup", "Setup"); err != nil {
		e.t.Fatal(err)
	}
	for _, op := range ops {
		if _, err := e.ed.Apply("setup", op); err != nil {
			e.t.Fatalf("%s: %v", edit.Describe(op), err)
		}
	}
	e.ed.Unlock("setup")
}

// Text lines up with the controls in its row, takes a style, and hidden
// parts leave no gap when browsing (issues #36, #37, #38).
func TestTextLayout(t *testing.T) {
	e := start(t)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	no := false
	// The dashboard's Refresh button is on row 10, columns 11-12.
	e.setUp(
		edit.Op{Op: "addPart", Card: "dashboard", Part: "note", Set: &edit.PartChanges{Kind: str("text"), Label: str("Three refunds wait"), Row: num(10), Span: num(6)}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "secret", Set: &edit.PartChanges{Kind: str("text"), Label: str("hidden"), Row: num(11), Visible: &no}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "section", Set: &edit.PartChanges{Kind: str("text"), Label: str("Later"), Row: num(12), Span: num(12), Props: map[string]any{"style": "heading", "align": "center"}}},
	)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`!!document.querySelector('[data-part="section"] .text')`)

	// The note sits beside Refresh: their middles line up.
	mid := func(sel string) float64 {
		return eval[float64](e, fmt.Sprintf(`(() => { const r = document.querySelector(%q).getBoundingClientRect(); return r.top + r.height / 2 })()`, sel))
	}
	if n, b := mid(`[data-part="note"] .text`), mid(`[data-part="refresh"] .part-btn`); n < b-2 || n > b+2 {
		t.Errorf("note's middle at %.0f, Refresh's at %.0f", n, b)
	}
	if a := eval[string](e, `getComputedStyle(document.querySelector('[data-part="note"] .text')).textAlign`); a != "start" && a != "left" {
		t.Errorf("note is aligned %s", a)
	}
	// The heading is styled, and moves up into the hidden part's row.
	if c := eval[string](e, `document.querySelector('[data-part="section"] .text').className`); c != "text text-heading text-align-center" {
		t.Errorf("heading classes = %q", c)
	}
	if r := eval[string](e, `document.querySelector('[data-part="section"]').style.gridRow`); r != "11 / span 1" {
		t.Errorf("heading row = %q", r)
	}
	// Edit mode shows the true grid.
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`document.querySelector('[data-part="section"]')?.style.gridRow === "12 / span 1"`)
}

// Images come from the stack's assets/, with alt text, a placeholder and a
// broken state (issue #40).
func TestImages(t *testing.T) {
	e := start(t)
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="#c33"/></svg>`
	if err := os.MkdirAll(filepath.Join(e.dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "assets", "flag.svg"), []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	image := func(id string, row int, props map[string]any) edit.Op {
		return edit.Op{Op: "addPart", Card: "dashboard", Part: id, Set: &edit.PartChanges{Kind: str("image"), Label: str(id), Row: num(row), Span: num(4), Height: num(2), Props: props}}
	}
	e.setUp(
		image("flag", 11, map[string]any{"src": "assets/flag.svg", "alt": "A red flag", "fit": "cover"}),
		image("blank", 13, nil),
		image("gone", 15, map[string]any{"src": "https://127.0.0.1:1/missing.png"}),
	)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelector('[data-part="flag"] img')?.naturalWidth > 0`)
	if got := eval[string](e, `(() => { const i = document.querySelector('[data-part="flag"] img'); return i.alt + "|" + i.className + "|" + new URL(i.src).pathname })()`); got != "A red flag|image image-cover|/assets/flag.svg" {
		t.Errorf("flag = %s", got)
	}
	e.waitFor(`!document.querySelector('[data-part="blank"] .placeholder').hidden && document.querySelector('[data-part="blank"] img').hidden`)
	e.waitFor(`!document.querySelector('[data-part="gone"] .placeholder-error').hidden`)
	if got := e.text(`[data-part="gone"] .placeholder-error`); got != "This image could not be loaded" {
		t.Errorf("broken = %q", got)
	}
}

// A picture is uploaded from an image part's settings and shown in it, and
// its alt text set (issue #41).
func TestUploadImage(t *testing.T) {
	e := start(t)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	e.setUp(edit.Op{Op: "addPart", Card: "dashboard", Part: "pic", Set: &edit.PartChanges{Kind: str("image"), Label: str("Picture"), Row: num(11), Span: num(4), Height: num(2)}})
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.run(chromedp.Click(css(`[data-part="pic"] .edit-overlay`)))
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-sub")].some(h => h.textContent === "Picture")`)

	// Choose a file as a person would; the input is hidden behind its button.
	eval[bool](e, `(() => {
		const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="#36c"/></svg>';
		const input = document.querySelector('.inspector input[type="file"]');
		const dt = new DataTransfer();
		dt.items.add(new File([svg], "Blue Square.svg", { type: "image/svg+xml" }));
		input.files = dt.files;
		input.dispatchEvent(new Event("change", { bubbles: true }));
		return true;
	})()`)
	e.eventually("the picture saved and shown", func(s *stack.Stack) bool {
		p := part(s.Card("dashboard").Parts, "pic")
		return s.HasAsset("assets/blue-square.svg") && p != nil && p.Props["src"] == "assets/blue-square.svg"
	})
	if data, err := os.ReadFile(filepath.Join(e.dir, "assets", "blue-square.svg")); err != nil || !strings.Contains(string(data), "<rect") {
		t.Errorf("file on disk: %q %v", data, err)
	}
	e.waitFor(`document.querySelector('[data-part="pic"] img')?.naturalWidth > 0`)
	// The new picture is offered in the picker, and alt text is asked for.
	e.waitFor(`document.querySelector('.inspector .asset[aria-pressed="true"]')?.title === "blue-square.svg"`)
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-warn")].some(p => p.textContent.startsWith("Add alt text"))`)
	e.typeInto(`.inspector input[placeholder="What the picture shows"]`, "A blue square")
	e.eventually("the alt text", func(s *stack.Stack) bool {
		return part(s.Card("dashboard").Parts, "pic").Props["alt"] == "A blue square"
	})
	e.screenshot(".inspector", "image-settings")
}

// The top bar's theme picker overrides the system's theme, and the choice
// is remembered (issue #42).
func TestThemeToggle(t *testing.T) {
	e := start(t)
	e.colorScheme("light")
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`!!document.querySelector(".theme-pick")`)
	bg := func() string { return eval[string](e, `getComputedStyle(document.body).backgroundColor`) }
	light := bg()
	choose := func(v string) {
		eval[bool](e, `(() => { const s = document.querySelector(".theme-pick"); s.value = "`+v+`"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	}
	choose("dark")
	if got := eval[string](e, `document.documentElement.dataset.theme ?? ""`); got != "dark" || bg() == light {
		t.Errorf("after choosing dark: data-theme %q, background %s (light was %s)", got, bg(), light)
	}
	// Remembered across a reload.
	e.run(chromedp.Reload())
	e.waitFor(`document.querySelector(".theme-pick")?.value === "dark" && document.documentElement.dataset.theme === "dark"`)
	// System follows the system again.
	choose("system")
	if got := eval[bool](e, `document.documentElement.hasAttribute("data-theme")`); got || bg() != light {
		t.Errorf("after choosing system: data-theme set %v, background %s", got, bg())
	}
	e.run(chromedp.Reload())
	e.waitFor(`document.querySelector(".theme-pick")?.value === "system"`)
	// Light wins over a dark system too.
	e.colorScheme("dark")
	e.waitFor(`getComputedStyle(document.body).backgroundColor !== "` + light + `"`)
	choose("light")
	if got := bg(); got != light {
		t.Errorf("light on a dark system: background %s, want %s", got, light)
	}
	e.screenshot(".topbar", "theme-picker")
}

// A stack's accent colour is used with contrast kept, however pale or dark,
// and its default theme shows until people choose their own (issue #43).
func TestStackAccent(t *testing.T) {
	// contrast is the WCAG ratio of two colours, as the page computes them.
	const contrast = `((a, b) => {
		const lum = (c) => {
			const m = c.trim().match(/^#(..)(..)(..)$/) ?? [];
			const lin = (h) => { const s = parseInt(h, 16) / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4 };
			return 0.2126 * lin(m[1]) + 0.7152 * lin(m[2]) + 0.0722 * lin(m[3]);
		};
		const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
		return (x + 0.05) / (y + 0.05);
	})`
	token := func(e *env, name string) string {
		return eval[string](e, `getComputedStyle(document.documentElement).getPropertyValue("`+name+`").trim()`)
	}
	check := func(e *env, accent, theme string) {
		t.Helper()
		ink, fill, text, soft := token(e, "--accent-ink"), token(e, "--accent"), token(e, "--accent-text"), token(e, "--accent-soft")
		surfaces := []string{"#f7f7f8", "#ffffff", "#f2f2f4", soft}
		if theme == "dark" {
			surfaces = []string{"#111114", "#18181c", "#1f1f24", soft}
		}
		for _, bg := range surfaces {
			if r := eval[float64](e, fmt.Sprintf(`%s(%q, %q)`, contrast, ink, bg)); r < 4.5 {
				t.Errorf("%s accent, %s theme: ink %s on %s is %.2f:1", accent, theme, ink, bg, r)
			}
		}
		if r := eval[float64](e, fmt.Sprintf(`%s(%q, %q)`, contrast, text, fill)); r < 4.5 {
			t.Errorf("%s accent, %s theme: button text %s on %s is %.2f:1", accent, theme, text, fill, r)
		}
	}
	for _, accent := range []string{"#f5e663", "#141414", "#2f7d6d"} {
		e := start(t)
		e.setUp(edit.Op{Op: "setTheme", ThemeSet: &edit.ThemeChanges{Accent: &accent, Mode: func() *string { s := "dark"; return &s }()}})
		e.colorScheme("light")
		e.run(chromedp.Navigate(e.url + "/#dashboard"))
		// The stack's default (dark) shows though the system is light.
		e.waitFor(`document.documentElement.dataset.theme === "dark"`)
		check(e, accent, "dark")
		eval[bool](e, `(() => { const s = document.querySelector(".theme-pick"); s.value = "light"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
		e.waitFor(`document.documentElement.dataset.theme === "light"`)
		check(e, accent, "light")
	}
}

// Buttons and text take tones, and a chart can show several series with a
// legend (issue #44).
func TestTonesAndSeries(t *testing.T) {
	e := start(t)
	e.setUp(showcase()...)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`!!document.querySelector('[data-part="t-danger"] .text')`)
	if got := eval[string](e, `document.querySelector('[data-part="purge"] button').className`); got != "btn part-btn btn-danger-fill" {
		t.Errorf("danger button = %q", got)
	}
	if got := eval[string](e, `document.querySelector('[data-part="save-all"] button').className`); got != "btn part-btn btn-primary" {
		t.Errorf("primary button = %q", got)
	}
	// A tone is told by an icon and words too, not colour alone.
	if got := eval[string](e, `document.querySelector('[data-part="t-warning"] .text').textContent`); got != "!Warning: Two refunds are over 500." {
		t.Errorf("warning text = %q", got)
	}
	// The chart has a legend naming both series, and a bar for each.
	e.waitFor(`document.querySelectorAll('[data-part="pending-amounts"] .chart-legend li').length === 2`)
	if got := e.text(`[data-part="pending-amounts"] .chart-legend`); !strings.Contains(got, "Amount") || !strings.Contains(got, "Customer id") {
		t.Errorf("legend = %q", got)
	}
	if n := eval[int](e, `document.querySelectorAll('[data-part="pending-amounts"] .chart-bar').length`); n != 6 {
		t.Errorf("bars = %d, want 6 (3 refunds x 2 series)", n)
	}
	e.screenshot("main", "showcase-"+"light")
}

// The logo is in the top bar and is the favicon (issue #45).
func TestLogo(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelector(".topbar img.logo")?.naturalWidth > 0`)
	if alt := eval[string](e, `document.querySelector(".topbar img.logo").alt`); alt != "" {
		t.Errorf("the logo beside the stack's name is decoration, but has alt %q", alt)
	}
	for _, path := range []string{"logo.svg", "favicon-32.png", "apple-touch-icon.png"} {
		if !eval[bool](e, `[...document.querySelectorAll('link[rel~="icon"], link[rel="apple-touch-icon"]')].some(l => l.getAttribute("href") === "`+path+`")`) {
			t.Errorf("no icon link to %s", path)
		}
		resp, err := http.Get(e.url + "/" + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("GET /%s = %d", path, resp.StatusCode)
		}
	}
	e.screenshot(".topbar", "topbar-logo")
}

// A skeleton shows until the first view; losing the connection says so and
// makes the card inert; reconnecting comes back to the same record
// (issue #46).
func TestConnectionStates(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#refund-request/2"))
	// A link names a record by its key.
	e.waitFor(`document.querySelector(".title")?.textContent === "Refund Request" && location.hash === "#refund-request/2"`)
	if got := e.text(".position"); got != "2 of 4" {
		t.Errorf("record 2 is at %s", got)
	}
	if eval[bool](e, `document.querySelector(".grid").classList.contains("loading") || !!document.querySelector(".skeleton")`) {
		t.Error("the skeleton should be gone once the view is drawn")
	}
	e.srv.CloseSessions()
	e.waitFor(`document.body.classList.contains("disconnected") && document.querySelector("main").inert`)
	if got := e.text(".status"); !strings.HasPrefix(got, "Connection lost. Reconnecting") {
		t.Errorf("status = %q", got)
	}
	e.screenshot("body", "disconnected")
	// It reconnects by itself, at the same record.
	e.waitFor(`!document.body.classList.contains("disconnected") && !document.querySelector("main").inert`)
	e.waitFor(`document.querySelector(".position")?.textContent === "2 of 4" && location.hash === "#refund-request/2"`)
}

// Tables sort by a column, wrap long text, and a row click still opens the
// row clicked after sorting (issue #48).
func TestTables(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
	amounts := func() string {
		return eval[string](e, `[...document.querySelectorAll('[data-part="pending"] tbody tr')].map(tr => tr.children[4].textContent).join(",")`)
	}
	before := amounts()
	sortBy := func(name string) {
		eval[bool](e, `(() => { [...document.querySelectorAll('[data-part="pending"] th .sort')].find(b => b.textContent.startsWith("`+name+`")).click(); return true })()`)
	}
	sortBy("Amount")
	if got := amounts(); got != "89,120,640" {
		t.Errorf("ascending by amount = %s (was %s)", got, before)
	}
	sortBy("Amount")
	if got := amounts(); got != "640,120,89" {
		t.Errorf("descending by amount = %s", got)
	}
	if got := eval[string](e, `document.querySelector('[data-part="pending"] th[aria-sort="descending"]')?.textContent ?? ""`); !strings.HasPrefix(got, "Amount") {
		t.Errorf("aria-sort is on %q", got)
	}
	// Long text wraps, with the whole of it on hover.
	if ws := eval[string](e, `getComputedStyle(document.querySelector('[data-part="pending"] td .cell')).whiteSpace`); ws == "nowrap" {
		t.Error("text cells should wrap")
	}
	if got := eval[string](e, `[...document.querySelectorAll('[data-part="pending"] td[title]')].map(td => td.title).join("|")`); !strings.Contains(got, "Wrong size, returned unopened") {
		t.Errorf("titles = %q", got)
	}
	// The first row is now refund 2 (640); clicking it opens refund 2.
	e.run(chromedp.Click(css(`[data-part="pending"] tbody tr:first-child`)))
	e.waitFor(`location.hash === "#refund-request/2"`)
}

// Empty tables name what is missing, and a background with no records
// offers a new one (issue #49).
func TestEmptyStates(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#refund-request/2"))
	e.waitFor(`!!document.querySelector('[data-part="history"] .table-empty')`)
	if got := e.text(`[data-part="history"] .table-empty`); got != "No history" {
		t.Errorf("empty history = %q", got)
	}
	// Delete every refund (each asks first; the test accepts).
	for i := 4; i > 0; i-- {
		e.click("Delete")
		e.confirm("Delete record")
		if i > 1 {
			e.waitFor(fmt.Sprintf(`document.querySelector(".position")?.textContent.endsWith("of %d")`, i-1))
		}
	}
	e.waitFor(`!document.querySelector(".empty").hidden`)
	if got := e.text(".empty p"); got != "There are no Refund Request records yet." {
		t.Errorf("empty background = %q", got)
	}
	e.screenshot("main", "empty-background")
	e.run(chromedp.Click(css(".empty button")))
	e.waitText(".position", "New record")
	e.waitFor(`document.querySelector(".empty").hidden`)
}

// Toasts can be closed and errors stay; dialogs have titles, start a
// destructive one on Cancel, and give focus back (issue #50).
func TestToastsAndDialogs(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#refund-request/1"))
	e.waitText(".position", "1 of 4")
	// Going somewhere that doesn't exist is an error, which stays until closed.
	e.run(chromedp.Navigate(e.url + "/#nowhere"))
	e.waitFor(`!!document.querySelector(".toast-error")`)
	if role := eval[string](e, `document.querySelector(".toast-error").getAttribute("role")`); role != "alert" {
		t.Errorf("error toast role = %q", role)
	}
	time.Sleep(5500 * time.Millisecond) // longer than information stays
	e.run(chromedp.Click(css(".toast-error .toast-close")))
	e.waitFor(`!document.querySelector(".toast-error")`)

	// Deleting a record asks in a titled dialog, starting on Cancel.
	e.run(chromedp.Navigate(e.url + "/#refund-request/1"))
	e.waitText(".position", "1 of 4")
	eval[bool](e, `(() => { [...document.querySelectorAll(".actions button")].find(b => b.textContent === "Delete").focus(); return true })()`)
	eval[bool](e, `(() => { document.activeElement.click(); return true })()`)
	e.waitFor(`!!document.querySelector("dialog[open] .dialog-title")`)
	if got := e.text("dialog[open] .dialog-title"); got != "Delete this record?" {
		t.Errorf("title = %q", got)
	}
	e.screenshot("dialog[open]", "delete-dialog")
	if got := eval[string](e, `document.activeElement.textContent`); got != "Cancel" {
		t.Errorf("focus starts on %q", got)
	}
	e.run(chromedp.KeyEvent(kb.Escape))
	e.waitFor(`!document.querySelector("dialog[open]")`)
	// Focus is back on the button that opened it, and nothing was deleted.
	if got := eval[string](e, `document.activeElement.textContent`); got != "Delete" {
		t.Errorf("focus after the dialog is on %q", got)
	}
	e.waitText(".position", "1 of 4")
}

// phone emulates a phone's screen, 390 by 844 CSS pixels.
func (e *env) phone() {
	e.t.Helper()
	if _, err := chromedp.Call(e.ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 1, Mobile: true}); err != nil {
		e.t.Fatal(err)
	}
}

// On a phone the page fits the screen, the cards are in a menu, targets are
// big enough to touch, and editing waits for a bigger screen (issue #51).
func TestPhone(t *testing.T) {
	e := start(t)
	e.phone()
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
	if w := eval[int](e, `document.documentElement.scrollWidth`); w > 390 {
		t.Errorf("the page is %dpx wide on a 390px screen", w)
	}
	if eval[bool](e, `getComputedStyle(document.querySelector(".topbar .nav")).display !== "none"`) {
		t.Error("the top bar's nav should give way to the menu")
	}
	small := eval[string](e, `[...document.querySelectorAll("button, select, input, summary")].filter(b => b.offsetParent && b.getBoundingClientRect().height < 44).map(b => b.textContent.trim() || b.getAttribute("aria-label") || b.className).slice(0, 5).join(" | ")`)
	if small != "" {
		t.Errorf("targets under 44px: %s", small)
	}
	// The menu goes to another card and closes.
	e.run(chromedp.Click(css(".nav-menu > summary")))
	e.waitFor(`document.querySelector(".nav-menu").open`)
	eval[bool](e, `(() => { [...document.querySelectorAll(".nav-menu-list .nav-item")].find(b => b.textContent === "Refund Request").click(); return true })()`)
	e.waitText(".title", "Refund Request")
	if eval[bool](e, `document.querySelector(".nav-menu").open`) {
		t.Error("the menu should close after choosing")
	}
	// ?edit on a phone says it needs a bigger screen instead.
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent.startsWith("Editing needs a wider screen"))`)
	if eval[bool](e, `document.body.classList.contains("edit-mode")`) {
		t.Error("a phone should not enter edit mode")
	}
}

// ? lists the shortcuts, and / opens Go to, which finds a record by its
// text and goes there (issue #52).
func TestShortcutsAndGoTo(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelectorAll('[data-part="pending"] tbody tr').length === 3`)
	e.run(chromedp.KeyEvent("?"))
	e.waitFor(`document.querySelector("dialog[open] .dialog-title")?.textContent === "Keyboard shortcuts"`)
	if got := eval[int](e, `document.querySelectorAll("dialog[open] .keys tr").length`); got != 5 {
		t.Errorf("%d shortcuts listed", got)
	}
	e.run(chromedp.KeyEvent(kb.Escape))
	e.waitFor(`!document.querySelector("dialog[open]")`)

	e.run(chromedp.KeyEvent("/"))
	e.waitFor(`document.activeElement === document.querySelector("dialog[open] input")`)
	// chromedp sends the "/" as its own character event, which a browser
	// doesn't after the cancelled keydown; clear it.
	eval[bool](e, `(() => { document.querySelector("dialog[open] input").value = ""; return true })()`)
	e.run(chromedp.KeyEvent("GRACE"))
	e.waitFor(`document.querySelectorAll("dialog[open] .goto-result").length === 1`)
	if got := e.text("dialog[open] .goto-result"); !strings.Contains(got, "Refund Request 2") || !strings.Contains(got, "grace@example.com") {
		t.Errorf("result = %q", got)
	}
	e.run(chromedp.KeyEvent(kb.Enter))
	e.waitFor(`!document.querySelector("dialog[open]") && location.hash === "#refund-request/2"`)
	e.waitText(".position", "2 of 4")

	// Ctrl+K opens it too; nothing found says so.
	e.run(chromedp.KeyEvent("k", chromedp.KeyModifiers(chromedp.ModifierCtrl)))
	e.waitFor(`document.activeElement === document.querySelector("dialog[open] input")`)
	e.run(chromedp.KeyEvent("zzz"))
	e.waitFor(`document.querySelector("dialog[open] .goto-status")?.textContent === 'Nothing matches "zzz"'`)
	e.screenshot("dialog[open]", "goto-empty")
}

// wav is a tenth of a second of silence, as a WAV file.
func wav() []byte {
	const rate, n = 8000, 800
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1) // PCM
	binary.LittleEndian.PutUint16(b[22:], 1) // mono
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate)
	binary.LittleEndian.PutUint16(b[32:], 1)
	binary.LittleEndian.PutUint16(b[34:], 8)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], n)
	for i := 44; i < len(b); i++ {
		b[i] = 128 // silence, 8-bit
	}
	return b
}

// writeMedia puts a sound, a poster and captions in a stack's assets/.
func writeMedia(t *testing.T, dir string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	for name, data := range map[string][]byte{
		"chime.wav":  wav(),
		"poster.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="9"><rect width="16" height="9" fill="#246"/></svg>`),
		"intro.vtt":  []byte("WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, "assets", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Audio and video parts show the browser's controls, never play by
// themselves, and a video has its poster and captions (issue #54).
func TestMedia(t *testing.T) {
	e := start(t)
	writeMedia(t, e.dir)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	e.setUp(
		edit.Op{Op: "addPart", Card: "dashboard", Part: "chime", Set: &edit.PartChanges{Kind: str("audio"), Label: str("Chime"), Row: num(11), Span: num(6), Props: map[string]any{"src": "assets/chime.wav"}}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "intro", Set: &edit.PartChanges{Kind: str("video"), Label: str("Introduction"), Row: num(12), Span: num(6), Height: num(4),
			Props: map[string]any{"src": "https://127.0.0.1:1/intro.mp4", "poster": "assets/poster.svg", "captions": "assets/intro.vtt"}}},
		edit.Op{Op: "addPart", Card: "dashboard", Part: "silent", Set: &edit.PartChanges{Kind: str("audio"), Label: str("Silent"), Row: num(16), Span: num(6)}},
	)
	e.run(chromedp.Navigate(e.url + "/#dashboard"))
	e.waitFor(`document.querySelector('[data-part="chime"] audio')?.readyState >= 1`)
	if got := eval[string](e, `(() => { const a = document.querySelector('[data-part="chime"] audio'); return [a.controls, a.autoplay, a.getAttribute("aria-label"), new URL(a.src).pathname].join("|") })()`); got != "true|false|Chime|/assets/chime.wav" {
		t.Errorf("audio = %s", got)
	}
	v := eval[string](e, `(() => { const v = document.querySelector('[data-part="intro"] video'); const tr = v.querySelector("track"); return [v.controls, v.autoplay, new URL(v.poster).pathname, tr.kind, new URL(tr.src).pathname].join("|") })()`)
	if v != "true|false|/assets/poster.svg|captions|/assets/intro.vtt" {
		t.Errorf("video = %s", v)
	}
	// A video that can't be loaded says so; a part with no file says that.
	e.waitFor(`!document.querySelector('[data-part="intro"] .placeholder-error').hidden`)
	if got := e.text(`[data-part="silent"] .placeholder`); got != "No audio yet" {
		t.Errorf("empty audio = %q", got)
	}
	e.screenshot("main", "media")

	// The inspector offers the stack's files of each kind.
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.run(chromedp.Click(css(`[data-part="intro"] .edit-overlay`)))
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-sub")].some(h => h.textContent === "Video")`)
	got := eval[string](e, `[...document.querySelectorAll(".inspector .insp-row")].filter(r => ["Poster", "Captions"].includes(r.firstChild.textContent)).map(r => r.firstChild.textContent + ":" + [...r.querySelectorAll("option")].map(o => o.value).join(",")).join(" ")`)
	if got != "Poster:,assets/poster.svg Captions:,assets/intro.vtt" {
		t.Errorf("poster and captions choices = %q", got)
	}
	e.screenshot(".inspector", "media-settings")
}

func TestScriptEditor(t *testing.T) {
	e := start(t)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitText(".topbar-actions button:last-child", "Done")

	e.click("Card script")
	e.waitFor(`document.querySelector("dialog[open] textarea.code")?.value.includes("on openCard")`)
	if got := e.text("dialog[open] .script-path"); got != "cards/dashboard/card.pat" {
		t.Errorf("script path = %q", got)
	}
	// The text is highlighted behind the textarea.
	e.waitFor(`document.querySelector("dialog[open] .code-hl .tok-kw")?.textContent === "on"`)
	if got := e.text(`dialog[open] .code-hl .tok-name`); got != "openCard" {
		t.Errorf("handler name token = %q", got)
	}

	// Save a script with a mistake: it is saved, and the problem is listed.
	e.run(chromedp.SetValue(css(`dialog[open] textarea.code`), "on openCard\n  notify nope\nend openCard\n"))
	e.click("Save")
	e.eventually("the script on disk", func(s *stack.Stack) bool {
		return strings.Contains(string(s.Card("dashboard").Script.Source), "notify nope")
	})
	e.waitFor(`[...document.querySelectorAll("dialog[open] .diag")].some(d => d.textContent.includes("nope is not set"))`)
	// The line is marked in the gutter and the word underlined.
	e.waitFor(`document.querySelectorAll("dialog[open] .code-gutter div")[1].classList.contains("line-error")`)
	if got := e.text(`dialog[open] .code-hl .mark-error`); got != "nope" {
		t.Errorf("underlined = %q", got)
	}
	e.screenshot(`dialog[open]`, "script-editor")

	// Clicking a problem puts the cursor on its line.
	e.run(chromedp.Click(css(`dialog[open] .diag`)))
	cursor := eval[int](e, `document.querySelector("dialog[open] textarea.code").selectionStart`)
	if want := len("on openCard\n  notify "); cursor != want {
		t.Errorf("cursor = %d, want %d", cursor, want)
	}

	e.click("Close")
	e.waitFor(`!document.querySelector("dialog[open]")`)
	e.waitFor(`[...document.querySelectorAll(".inspector .diag")].some(d => d.textContent.includes("nope is not set"))`)
}

func TestAIPanel(t *testing.T) {
	e := start(t,
		message("tool_use", toolUse("t1", "edit", map[string]any{"op": map[string]any{
			"op": "addPart", "card": "dashboard", "part": "export",
			"set": map[string]any{"kind": "button", "label": "Export", "row": 11, "col": 1, "span": 2},
		}})),
		message("end_turn", map[string]any{"type": "text", "text": "Added an Export button."}),
	)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitFor(`!!document.querySelector(".ai-input")`)

	e.run(chromedp.SendKeys(css(`.ai-input`), "Add an export button"))
	e.click("Ask")
	e.waitText(".ai-summary", "Added an Export button.")
	if got := e.text(".ai-changes li"); got != `Add button "Export" to card dashboard` {
		t.Errorf("change = %q", got)
	}
	if got := e.text(".ai-usage"); got != "2 requests · 4 tokens · under $0.01" {
		t.Errorf("usage = %q", got)
	}
	if s, _ := stack.Load(e.dir); part(s.Card("dashboard").Parts, "export") != nil {
		t.Fatal("a proposal must not be saved before Apply")
	}

	e.click("Apply")
	e.eventually("the applied proposal", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "export") != nil })
	e.waitFor(`!!document.querySelector('[data-part="export"]') && !!document.querySelector(".ai-input")`)
}

// A proposal can still be applied after the tab reconnects, which starts a
// new connection: Apply sends the edits that were reviewed.
func TestAIApplyAfterReconnect(t *testing.T) {
	e := start(t,
		message("tool_use", toolUse("t1", "edit", map[string]any{"op": map[string]any{
			"op": "addPart", "card": "dashboard", "part": "export",
			"set": map[string]any{"kind": "button", "label": "Export", "row": 11, "col": 1, "span": 2},
		}})),
		message("end_turn", map[string]any{"type": "text", "text": "Added an Export button."}),
	)
	e.run(chromedp.Navigate(e.url + "/?edit#dashboard"))
	e.waitFor(`!!document.querySelector(".ai-input")`)
	e.run(chromedp.SendKeys(css(`.ai-input`), "Add an export button"))
	e.click("Ask")
	e.waitText(".ai-summary", "Added an Export button.")

	e.srv.CloseSessions()
	e.waitFor(`document.body.classList.contains("disconnected")`)
	e.waitFor(`!document.body.classList.contains("disconnected") && document.body.classList.contains("edit-mode")`)

	e.click("Apply")
	e.eventually("the applied proposal", func(s *stack.Stack) bool { return part(s.Card("dashboard").Parts, "export") != nil })
	e.waitFor(`!!document.querySelector('[data-part="export"]')`)
}

// ---------------------------------------------------------------------------
// A fake Messages API for the AI panel.

type fakeAPI struct {
	mu      sync.Mutex
	replies []string
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	rep := `{"type":"error","error":{"type":"api_error","message":"no more replies"}}`
	if len(f.replies) > 0 {
		rep, f.replies = f.replies[0], f.replies[1:]
	}
	f.mu.Unlock()
	aitest.Reply(w, body, http.StatusOK, rep)
}

func message(stop string, content ...any) string {
	b, _ := json.Marshal(map[string]any{
		"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		"content": content, "stop_reason": stop, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	return string(b)
}

func toolUse(id, name string, input any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

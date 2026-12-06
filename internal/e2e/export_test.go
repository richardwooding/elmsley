package e2e

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/richardwooding/elmsley/internal/bundle"
)

// fakePlayers is a directory with a stand-in Linux player, for exporting.
func fakePlayers(t *testing.T) *bundle.Players {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "elmsley-player_linux-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("elmsley-player")
	w.Write([]byte("\x7fELF stand-in player"))
	zw.Close()
	f.Close()
	return &bundle.Players{Dir: dir}
}

// The editor exports the stack as a desktop app: it chooses a platform,
// says what to expect, and hands over the download.
func TestExportApp(t *testing.T) {
	e := startExample(t, "calculator")
	e.run(chromedp.Navigate(e.url + "/?edit#calculator"))
	e.waitText(".topbar-actions button:last-child", "Done")
	e.waitFor(`[...document.querySelectorAll(".inspector button")].some(b => b.textContent === "Export as app")`)
	eval[bool](e, `(() => { const s = [...document.querySelectorAll(".inspector select")].find(s => [...s.options].some(o => o.value === "linux-amd64")); s.value = "linux-amd64"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	e.waitFor(`[...document.querySelectorAll(".inspector .insp-note")].some(p => p.textContent.includes("WebKitGTK"))`)
	e.click("Export as app")
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent === "Downloading calculator-linux-amd64.tar.gz")`)
	e.waitFor(`[...document.querySelectorAll(".inspector button")].some(b => b.textContent === "Export as app" && !b.disabled)`)

	// A platform with no player says why.
	eval[bool](e, `(() => { const s = [...document.querySelectorAll(".inspector select")].find(s => [...s.options].some(o => o.value === "windows-amd64")); s.value = "windows-amd64"; s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`)
	e.click("Export as app")
	e.waitFor(`[...document.querySelectorAll(".toast-text")].some(t => t.textContent.startsWith("there is no Windows (x64) player in "))`)
	e.waitFor(`[...document.querySelectorAll(".inspector button")].some(b => b.textContent === "Export as app" && !b.disabled)`)
}

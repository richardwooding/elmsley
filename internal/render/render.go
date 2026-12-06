// Package render draws a stack's cards as people see them, in headless
// Chrome, so the AI authoring agent can look at its work. Each picture is
// of a stack served for that call only, on 127.0.0.1, with its seed data.
package render

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/web"
)

// maxHeight bounds a picture's height in CSS pixels, so a very long card
// doesn't make a huge image.
const maxHeight = 2400

// Renderer draws cards with one headless Chrome, started on first use and
// kept until Close. It is safe for concurrent use.
type Renderer struct {
	mu      sync.Mutex
	probed  bool
	ok      bool
	browser context.Context // the browser, once started
	stop    func()
}

// New returns a renderer; Chrome starts when it is first needed.
func New() *Renderer { return &Renderer{} }

// Available reports whether Chrome can be started here. The answer is
// found once and remembered.
func (r *Renderer) Available(ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.probed {
		r.probed = true
		r.ok = r.start() == nil
	}
	return r.ok
}

// start launches Chrome; r.mu is held.
func (r *Renderer) start() error {
	if r.browser != nil {
		return nil
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(1280, 900))
	if os.Getenv("CI") != "" || os.Geteuid() == 0 {
		// CI runners and containers often block the user namespaces
		// Chrome's sandbox needs; it only ever loads our own pages.
		opts = append(opts, chromedp.NoSandbox)
	}
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	browser, cancelBrowser := chromedp.NewContext(alloc)
	// The first action starts the browser, which lives as long as the
	// context it ran on: so not a timeout's context. A slow start is
	// abandoned by cancelling the browser itself.
	slow := time.AfterFunc(15*time.Second, cancelBrowser)
	err := chromedp.Do(browser, chromedp.Navigate("about:blank"))
	slow.Stop()
	if err != nil {
		cancelBrowser()
		cancelAlloc()
		return fmt.Errorf("could not start Chrome: %v", err)
	}
	r.browser = browser
	r.stop = func() { cancelBrowser(); cancelAlloc() }
	return nil
}

// Close stops Chrome.
func (r *Renderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != nil {
		r.stop()
		r.stop, r.browser = nil, nil
	}
}

// Card draws the card or bound background (its first record) with the
// given ID, at desktop width or a phone's, and returns a JPEG.
func (r *Renderer) Card(ctx context.Context, s *stack.Stack, id string, phone bool) ([]byte, string, error) {
	title := ""
	if c := s.Card(id); c != nil {
		title = c.Name
	} else if b := s.Background(id); b != nil && b.IsBound() {
		title = b.Name
	} else {
		return nil, "", fmt.Errorf("there is no card or bound background %q", id)
	}
	r.mu.Lock()
	err := r.start()
	browser := r.browser
	r.mu.Unlock()
	if err != nil {
		return nil, "", err
	}

	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		return nil, "", err
	}
	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
		User: func(*http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text("user")).Set("role", interp.Text("admin"))
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	defer func() {
		srv.CloseSessions()
		hs.Close()
	}()

	tab, closeTab := chromedp.NewContext(browser)
	defer closeTab()
	tab, cancel := context.WithTimeout(tab, 30*time.Second)
	defer cancel()
	stopOnCancel := context.AfterFunc(ctx, cancel)
	defer stopOnCancel()

	width, height, mobile := int64(1280), int64(900), false
	if phone {
		width, height, mobile = 390, 844, true
	}
	if _, err := chromedp.Call(tab, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: width, Height: height, DeviceScaleFactor: 1, Mobile: mobile}); err != nil {
		return nil, "", err
	}
	if err := chromedp.Do(tab, chromedp.Navigate("http://"+ln.Addr().String()+"/#"+id)); err != nil {
		return nil, "", err
	}
	ready := fmt.Sprintf(`document.querySelector(".title")?.textContent === %q && !document.querySelector(".skeleton")`, title)
	if err := waitFor(tab, ready); err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", fmt.Errorf("the card %q did not finish drawing", id)
	}
	time.Sleep(300 * time.Millisecond) // charts draw after layout
	full, err := chromedp.Run(tab, chromedp.Evaluate[float64](`document.documentElement.scrollHeight`))
	if err != nil {
		return nil, "", err
	}
	quality := int64(80)
	shot, err := chromedp.Call(tab, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format:                page.CaptureScreenshotFormatJpeg,
		Quality:               &quality,
		CaptureBeyondViewport: ptr(true),
		FromSurface:           ptr(true),
		Clip:                  &page.Viewport{Width: float64(width), Height: min(max(full, float64(height)), maxHeight), Scale: 1},
	})
	if err != nil {
		return nil, "", err
	}
	return shot.Data, "image/jpeg", nil
}

func ptr[T any](v T) *T { return &v }

// waitFor polls a condition; right after a navigation the poll can land on
// the old page's context, which goes away, so that is retried.
func waitFor(ctx context.Context, cond string) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := chromedp.Run(ctx, chromedp.Poll[bool](cond, chromedp.WithPollingTimeout(time.Until(deadline))))
		if err == nil || !strings.Contains(err.Error(), "Cannot find context") || time.Now().After(deadline) {
			return err
		}
	}
}

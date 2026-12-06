package bundle

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"regexp"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
)

// The player archives in a release hold, for each platform:
//
//	darwin-universal  Elmsley Player.app/…
//	windows-*         elmsley-player.exe
//	linux-*           elmsley-player
const (
	playerApp = "Elmsley Player.app/"
	playerExe = "elmsley-player"
)

// Export makes the download for a stack named name on platform: the
// player archive with the stack zip in it, renamed for the stack. It
// returns the download's file name and contents.
func Export(name string, stackZip []byte, platform string, player []byte) (string, []byte, error) {
	if !ValidPlatform(platform) {
		return "", nil, fmt.Errorf("there is no player for %q", platform)
	}
	zr, err := zip.NewReader(bytes.NewReader(player), int64(len(player)))
	if err != nil {
		return "", nil, fmt.Errorf("the %s player is damaged: %v", PlatformNames[platform], err)
	}
	file := fileName(name)
	switch {
	case strings.HasPrefix(platform, "darwin"):
		data, err := macApp(zr, file, Slug(name), stackZip)
		return file + "-macOS.zip", data, err
	case strings.HasPrefix(platform, "windows"):
		exe, err := readFile(zr, playerExe+".exe")
		if err != nil {
			return "", nil, err
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		h := &zip.FileHeader{Name: file + ".exe", Method: zip.Deflate, Modified: time.Now()}
		w, err := zw.CreateHeader(h)
		if err == nil {
			_, err = w.Write(Append(exe, stackZip))
		}
		if err == nil {
			err = zw.Close()
		}
		arch := strings.TrimPrefix(platform, "windows-")
		return file + "-Windows-" + arch + ".zip", buf.Bytes(), err
	default:
		exe, err := readFile(zr, playerExe)
		if err != nil {
			return "", nil, err
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		body := Append(exe, stackZip)
		err = tw.WriteHeader(&tar.Header{Name: Slug(name), Mode: 0o755, Size: int64(len(body)), ModTime: time.Now(), Typeflag: tar.TypeReg})
		if err == nil {
			_, err = tw.Write(body)
		}
		if err == nil {
			err = tw.Close()
		}
		if err == nil {
			err = gz.Close()
		}
		arch := strings.TrimPrefix(platform, "linux-")
		return Slug(name) + "-linux-" + arch + ".tar.gz", buf.Bytes(), err
	}
}

func readFile(zr *zip.Reader, name string) ([]byte, error) {
	f, err := zr.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the player has no %s", name)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// macApp copies the player's app bundle as <file>.app, keeping each file's
// mode, renames it in Info.plist, and adds the stack as
// Contents/Resources/stack.zip.
func macApp(zr *zip.Reader, file, slug string, stackZip []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	app := file + ".app/"
	found := false
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, playerApp) {
			continue
		}
		found = true
		rest := strings.TrimPrefix(f.Name, playerApp)
		if rest == "Contents/Resources/stack.zip" {
			continue
		}
		h := f.FileHeader
		h.Name = app + rest
		if f.FileInfo().IsDir() {
			if _, err := zw.CreateHeader(&h); err != nil {
				return nil, err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		if rest == "Contents/Info.plist" {
			data = renamePlist(data, file, "dev.elmsley.app."+slug)
		}
		h.Method = zip.Deflate
		h.CompressedSize64, h.UncompressedSize64, h.CRC32 = 0, 0, 0
		w, err := zw.CreateHeader(&h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, errors.New("the macOS player has no app bundle")
	}
	h := &zip.FileHeader{Name: app + "Contents/Resources/stack.zip", Method: zip.Store, Modified: time.Now()}
	h.SetMode(0o644)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(stackZip); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var plistKey = regexp.MustCompile(`(<key>(CFBundleName|CFBundleDisplayName|CFBundleIdentifier)</key>\s*<string>)[^<]*(</string>)`)

// renamePlist gives an app bundle's Info.plist the stack's name and
// identifier.
func renamePlist(plist []byte, name, id string) []byte {
	return plistKey.ReplaceAllFunc(plist, func(m []byte) []byte {
		g := plistKey.FindSubmatch(m)
		v := name
		if string(g[2]) == "CFBundleIdentifier" {
			v = id
		}
		return append(append(append([]byte{}, g[1]...), html.EscapeString(v)...), g[3]...)
	})
}

// Build exports the stack in dir for platform: it checks the stack, packs
// it, fetches the player and joins them. Stacks with errors are refused, as
// serve refuses them.
func Build(ctx context.Context, dir, platform string, players *Players) (string, []byte, error) {
	s, err := stack.Load(dir)
	if err != nil {
		return "", nil, err
	}
	var problems []string
	for _, d := range stackcheck.Stack(s) {
		if d.Severity == check.Error {
			problems = append(problems, d.String())
		}
	}
	if len(problems) > 0 {
		return "", nil, fmt.Errorf("fix the stack's errors before exporting it:\n%s", strings.Join(problems, "\n"))
	}
	stackZip, err := Pack(dir)
	if err != nil {
		return "", nil, err
	}
	player, err := players.Get(ctx, platform)
	if err != nil {
		return "", nil, err
	}
	return Export(s.Name, stackZip, platform, player)
}

// Current is the platform of this computer, if a player exists for it.
func Current() string {
	if goruntime.GOOS == "darwin" {
		return "darwin-universal"
	}
	p := goruntime.GOOS + "-" + goruntime.GOARCH
	if ValidPlatform(p) {
		return p
	}
	return ""
}

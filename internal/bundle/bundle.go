// Package bundle turns a stack into a desktop app: it packs the stack's
// files into a zip and joins that to a prebuilt player (cmd/elmsley-player)
// for one platform, and the player finds it again when it starts.
//
// On Windows and Linux the zip follows the player executable, then its
// length and a magic word (a trailer); on macOS it is
// Contents/Resources/stack.zip inside the app bundle, so the executable is
// untouched.
package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/richardwooding/elmsley/internal/stack"
)

// Platforms are the platforms a stack can be exported for, as
// <os>-<arch>; macOS players are universal.
var Platforms = []string{"darwin-universal", "windows-amd64", "windows-arm64", "linux-amd64", "linux-arm64"}

// PlatformNames are the platforms as people know them, for the editor.
var PlatformNames = map[string]string{
	"darwin-universal": "macOS",
	"windows-amd64":    "Windows (x64)",
	"windows-arm64":    "Windows (Arm)",
	"linux-amd64":      "Linux (x64)",
	"linux-arm64":      "Linux (Arm)",
}

// ValidPlatform reports whether p is one of Platforms.
func ValidPlatform(p string) bool {
	for _, q := range Platforms {
		if p == q {
			return true
		}
	}
	return false
}

const magic = "ELMSTACK"

// Pack zips the files the stack format owns from the stack directory dir:
// never a workspace's elmsley.yaml (which holds secrets) or anything else
// beside them.
func Pack(dir string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, root := range stack.OwnedRoots {
		err := filepath.WalkDir(filepath.Join(dir, root), func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			if !d.Type().IsRegular() {
				return nil // no symbolic links out of the stack
			}
			if root == "assets" && stack.AssetType(d.Name()) == "" {
				return nil
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			w, err := zw.Create(filepath.ToSlash(rel))
			if err != nil {
				return err
			}
			_, err = w.Write(data)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Append returns the executable exe with the stack zip joined to its end.
func Append(exe, stackZip []byte) []byte {
	out := make([]byte, 0, len(exe)+len(stackZip)+16)
	out = append(out, exe...)
	out = append(out, stackZip...)
	out = binary.LittleEndian.AppendUint64(out, uint64(len(stackZip)))
	return append(out, magic...)
}

// Find returns the stack zip of the running player at exePath: inside its
// macOS app bundle, or joined to the executable. It returns nil, nil for a
// player with no stack.
func Find(exePath string) ([]byte, error) {
	res := filepath.Join(filepath.Dir(exePath), "..", "Resources", "stack.zip")
	if data, err := os.ReadFile(res); err == nil {
		return data, nil
	}
	f, err := os.Open(exePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size < 16 {
		return nil, nil
	}
	tail := make([]byte, 16)
	if _, err := f.ReadAt(tail, size-16); err != nil {
		return nil, err
	}
	if string(tail[8:]) != magic {
		return nil, nil
	}
	n := int64(binary.LittleEndian.Uint64(tail[:8]))
	if n <= 0 || n > size-16 {
		return nil, errors.New("the app's stack is damaged")
	}
	data := make([]byte, n)
	if _, err := f.ReadAt(data, size-16-n); err != nil {
		return nil, err
	}
	return data, nil
}

// Hash is a short fingerprint of a stack zip, to tell versions apart.
func Hash(stackZip []byte) string {
	sum := sha256.Sum256(stackZip)
	return hex.EncodeToString(sum[:6])
}

// Extract writes a stack zip's files under dir, refusing any path that
// would land outside it.
func Extract(stackZip []byte, dir string) error {
	zr, err := zip.NewReader(bytes.NewReader(stackZip), int64(len(stackZip)))
	if err != nil {
		return fmt.Errorf("the app's stack is damaged: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("the app's stack has a bad file name %q", f.Name)
		}
		if d := path.Dir(name); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w, err := root.Create(name)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(w, rc)
		rc.Close()
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Slug is a stack name as a lowercase file and identifier name:
// "Ballast & Bounty" is "ballast-bounty".
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimSuffix(b.String(), "-")
	if s == "" {
		return "stack"
	}
	return s
}

// fileName is a stack name made safe as a file name on every platform.
func fileName(name string) string {
	s := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	s = strings.Trim(s, ". ")
	if s == "" {
		return "Stack"
	}
	return s
}

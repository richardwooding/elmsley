package stack

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// AssetTypes maps the file extensions a stack's assets/ directory may hold
// to their media types. Other files there are ignored.
var AssetTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

// ImageFits are the values of an image part's fit prop; the first is the
// default.
var ImageFits = []string{"contain", "cover"}

// AssetType is the media type of an asset path, or "" if assets of that
// kind are not served.
func AssetType(name string) string { return AssetTypes[strings.ToLower(path.Ext(name))] }

// HasAsset reports whether the stack has the asset at rel, a path inside
// assets/ such as "assets/ship.svg".
func (s *Stack) HasAsset(rel string) bool { return slices.Contains(s.Assets, rel) }

// assets lists the files under assets/ of a served type, as slash paths
// from the stack directory ("assets/ship.svg"), sorted.
func (l *loader) assets(s *Stack) {
	root := filepath.Join(l.dir, "assets")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || AssetType(d.Name()) == "" || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(l.dir, p)
		if err != nil {
			return err
		}
		s.Assets = append(s.Assets, filepath.ToSlash(rel))
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.errorf("assets", "%v", err)
	}
	slices.Sort(s.Assets)
}

// OpenAsset opens one of the stack's assets for reading, given its path
// inside assets/ ("ship.svg"). The path must stay inside assets/: os.Root
// refuses "..", absolute paths and symbolic links that lead out.
func (s *Stack) OpenAsset(name string) (*os.File, error) {
	if AssetType(name) == "" {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(filepath.Join(s.Dir, "assets"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(name))
}

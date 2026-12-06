package bundle

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// maxPlayer bounds a downloaded player archive.
const maxPlayer = 256 << 20

// Players finds the prebuilt player for a platform: in Dir if set (local
// builds), otherwise from the GitHub release of Version (the latest
// release for a development build), verified against the release's player
// checksums and cached in CacheDir.
type Players struct {
	Dir      string       // a directory of elmsley-player_<platform>.zip files; overrides downloading
	Version  string       // Elmsley's version, e.g. "0.11.0"; "" or "dev" means the latest release
	CacheDir string       // where downloads are kept; "" means no cache
	BaseURL  string       // the repository's address; "" means GitHub
	APIURL   string       // the releases API; "" means GitHub's
	Client   *http.Client // nil means http.DefaultClient
}

const (
	repoURL = "https://github.com/richardwooding/elmsley"
	apiURL  = "https://api.github.com/repos/richardwooding/elmsley"
)

// Get returns the player archive for platform.
func (p *Players) Get(ctx context.Context, platform string) ([]byte, error) {
	if !ValidPlatform(platform) {
		return nil, fmt.Errorf("there is no player for %q", platform)
	}
	if p.Dir != "" {
		return p.local(platform)
	}
	version := strings.TrimPrefix(p.Version, "v")
	if version == "" || version == "dev" {
		v, err := p.latest(ctx)
		if err != nil {
			return nil, err
		}
		version = v
	}
	name := "elmsley-player_" + version + "_" + platform + ".zip"
	var cached string
	if p.CacheDir != "" {
		cached = filepath.Join(p.CacheDir, version, name)
		if data, err := os.ReadFile(cached); err == nil {
			return data, nil
		}
	}
	sums, err := p.fetch(ctx, p.base()+"/releases/download/v"+version+"/elmsley-player_"+version+"_checksums.txt", 1<<20)
	if err != nil {
		return nil, p.unavailable(platform, version, err)
	}
	want := checksum(sums, name)
	if want == "" {
		return nil, fmt.Errorf("release %s has no %s player", version, PlatformNames[platform])
	}
	data, err := p.fetch(ctx, p.base()+"/releases/download/v"+version+"/"+name, maxPlayer)
	if err != nil {
		return nil, p.unavailable(platform, version, err)
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("the downloaded %s player does not match its checksum", PlatformNames[platform])
	}
	if cached != "" {
		if err := os.MkdirAll(filepath.Dir(cached), 0o755); err == nil {
			_ = os.WriteFile(cached, data, 0o644)
		}
	}
	return data, nil
}

func (p *Players) unavailable(platform, version string, err error) error {
	return fmt.Errorf("could not download the %s player for Elmsley %s (%v); check the connection, or build players locally and pass --players", PlatformNames[platform], version, err)
}

// local reads elmsley-player_<platform>.zip, or a versioned
// elmsley-player_<version>_<platform>.zip, from Dir.
func (p *Players) local(platform string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(p.Dir, "elmsley-player_"+platform+".zip"))
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return data, err
	}
	matches, _ := filepath.Glob(filepath.Join(p.Dir, "elmsley-player_*_"+platform+".zip"))
	if len(matches) == 0 {
		return nil, fmt.Errorf("there is no %s player in %s", PlatformNames[platform], p.Dir)
	}
	return os.ReadFile(matches[len(matches)-1])
}

func (p *Players) latest(ctx context.Context) (string, error) {
	api := p.APIURL
	if api == "" {
		api = apiURL
	}
	data, err := p.fetch(ctx, api+"/releases/latest", 1<<20)
	if err != nil {
		return "", fmt.Errorf("could not find the latest Elmsley release (%v)", err)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(data, &rel); err != nil || rel.Tag == "" {
		return "", errors.New("could not find the latest Elmsley release")
	}
	return strings.TrimPrefix(rel.Tag, "v"), nil
}

func (p *Players) base() string {
	if p.BaseURL != "" {
		return p.BaseURL
	}
	return repoURL
}

func (p *Players) fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "elmsley")
	c := p.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("the download is too big")
	}
	return data, nil
}

// checksum finds name's SHA-256 in a sha256sum-style list.
func checksum(sums []byte, name string) string {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

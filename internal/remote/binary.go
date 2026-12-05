package remote

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
)

// AssetName is the release file name for a platform: regno-pulse-linux-arm64, ...-windows-amd64.exe.
func AssetName(goos, goarch string) string {
	n := "regno-pulse-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

// CacheDir holds release binaries downloaded for other platforms.
func CacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "regno-pulse", core.Version)
}

// ReleaseBase is where release files are downloaded from.
var ReleaseBase = core.Repo + "/releases/download"

// BinaryFor finds a Regno Pulse program for another machine's platform, in this order:
// this program itself (same platform), a file with the release name next to it, the cache,
// or a download of this version's release file (checked against the release's checksums).
func BinaryFor(ctx context.Context, goos, goarch string) (string, error) {
	self, err := os.Executable()
	if err == nil && goos == runtime.GOOS && goarch == runtime.GOARCH {
		return self, nil
	}
	name := AssetName(goos, goarch)
	if err == nil {
		if p := filepath.Join(filepath.Dir(self), name); fileExists(p) {
			return p, nil
		}
	}
	cached := filepath.Join(CacheDir(), name)
	if fileExists(cached) {
		return cached, nil
	}
	if strings.Contains(core.Version, "dev") {
		return "", fmt.Errorf("this is a development build, so there is no release file for %s/%s to download; put %s next to this program or in %s",
			goos, goarch, name, CacheDir())
	}
	if err := download(ctx, name, cached); err != nil {
		return "", fmt.Errorf("need %s for %s/%s: %v (or put the file in %s)", name, goos, goarch, err, CacheDir())
	}
	return cached, nil
}

func download(ctx context.Context, name, dest string) error {
	base := ReleaseBase + "/v" + core.Version + "/"
	sums, err := fetch(ctx, base+"checksums.txt", 1<<20)
	if err != nil {
		return fmt.Errorf("checksums: %v", err)
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return fmt.Errorf("%s is not in the release checksums", name)
	}
	body, err := fetch(ctx, base+name, 200<<20)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("download of %s does not match its checksum (got %s, want %s); not used", name, got, want)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".part"
	if err := os.WriteFile(tmp, body, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "regno-pulse/"+core.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

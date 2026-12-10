package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Limits on downloads. Variables so tests can shrink them.
var (
	// maxZip is the most a release app may weigh. A real one is about 7 MB.
	maxZip int64 = 50 << 20
	// maxSig is the most a signature file may weigh. A real one is 64 bytes.
	maxSig int64 = 1 << 10
)

// NewClient is the only HTTP client used for the update check and download. It
// has a time limit, and it follows at most five redirects, every one of them to
// https.
func NewClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute, CheckRedirect: httpsOnly}
}

func httpsOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing a redirect to %s", req.URL.Scheme)
	}
	return nil
}

// fetch downloads url into w, counting the bytes it really reads, and returns
// the SHA-256 of them. It fails when more than limit bytes arrive.
func fetch(ctx context.Context, client *http.Client, url string, w io.Writer, limit int64) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	if !strings.HasPrefix(url, "https://") {
		return sum, fmt.Errorf("refusing to download from %q", url)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return sum, err
	}
	req.Header.Set("User-Agent", "apple-music-bridge")
	resp, err := client.Do(req)
	if err != nil {
		return sum, fmt.Errorf("could not download the update: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return sum, fmt.Errorf("the download answered %s", resp.Status)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return sum, fmt.Errorf("the download was cut short: %w", err)
	}
	if n > limit {
		return sum, fmt.Errorf("the download is larger than the %d bytes allowed", limit)
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

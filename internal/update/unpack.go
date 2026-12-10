package update

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// AppName is the folder every release zip holds, and nothing else.
const AppName = "Apple Music Bridge.app"

// Limits on what a zip may hold. Variables so tests can shrink them.
var (
	maxEntries        = 500
	maxUnpacked int64 = 100 << 20
)

// Unpack extracts a release zip into dest, which must exist. It is strict
// because the zip is not trusted until its signature has been checked: only
// regular files and folders, only inside one AppName folder, no links, no
// paths that climb out, and limits on how much it may write.
func Unpack(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("the download is not a zip file: %w", err)
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > maxEntries {
		return errors.New("the download holds too many files")
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	seen := map[string]bool{}
	var total int64
	for _, f := range zr.File {
		name := f.Name
		if strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
			return fmt.Errorf("the download holds an unsafe path: %q", name)
		}
		clean := path.Clean(name)
		if !filepath.IsLocal(clean) || (clean != AppName && !strings.HasPrefix(clean, AppName+"/")) {
			return fmt.Errorf("the download holds something outside %s: %q", AppName, name)
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return fmt.Errorf("the download lists %q twice", name)
		}
		seen[key] = true

		mode := f.Mode()
		switch {
		case mode.IsDir():
			if err := root.MkdirAll(clean, 0o755); err != nil {
				return err
			}
		case mode.IsRegular():
			if err := root.MkdirAll(path.Dir(clean), 0o755); err != nil {
				return err
			}
			perm := fs.FileMode(0o644)
			if mode&0o100 != 0 {
				perm = 0o755
			}
			n, err := extract(root, clean, f, perm, maxUnpacked-total)
			if err != nil {
				return err
			}
			total += n
		default:
			return fmt.Errorf("the download holds a link or special file: %q", name)
		}
	}
	exe := filepath.Join(dest, AppName, "Contents", "MacOS", "apple-music-bridge")
	if st, err := os.Stat(exe); err != nil || !st.Mode().IsRegular() || st.Mode()&0o100 == 0 {
		return errors.New("the download does not hold the bridge program")
	}
	return nil
}

// extract writes one file and returns the bytes it really wrote.
func extract(root *os.Root, name string, f *zip.File, perm fs.FileMode, room int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(rc, room+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if n > room {
		return n, errors.New("the download unpacks to more than the limit")
	}
	return n, nil
}

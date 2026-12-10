package update

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// BundleID is the identifier of the app. An update must carry the same one.
const BundleID = "io.github.ubahmapk.apple-music-bridge"

// bundleInfo reads the identifier and version from an app's Info.plist. It only
// understands the plain XML plist that scripts/bundle.sh writes.
func bundleInfo(app string) (id, version string, err error) {
	f, err := os.Open(filepath.Join(app, "Contents", "Info.plist")) //nolint:gosec // app is a folder this package unpacked itself
	if err != nil {
		return "", "", err
	}
	defer func() { _ = f.Close() }()
	dec := xml.NewDecoder(io.LimitReader(f, 64<<10))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	values := map[string]string{}
	var key string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("the app's Info.plist could not be read: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || (start.Name.Local != "key" && start.Name.Local != "string") {
			continue
		}
		var text string
		if err := dec.DecodeElement(&text, &start); err != nil {
			return "", "", fmt.Errorf("the app's Info.plist could not be read: %w", err)
		}
		if start.Name.Local == "key" {
			key = text
		} else if key != "" {
			values[key] = text
			key = ""
		}
	}
	return values["CFBundleIdentifier"], values["CFBundleShortVersionString"], nil
}

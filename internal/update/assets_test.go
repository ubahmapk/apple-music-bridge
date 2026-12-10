package update

import (
	"net/http"
	"strings"
	"testing"
)

func assetsBody(tag string, assets ...[2]string) string {
	var list []string
	for _, a := range assets {
		list = append(list, `{"name":"`+a[0]+`","browser_download_url":"`+a[1]+`"}`)
	}
	return `{"tag_name":"` + tag + `","html_url":"` + Page + `/tag/` + tag + `","assets":[` + strings.Join(list, ",") + `]}`
}

func TestCheckFindsTheSignedDownload(t *testing.T) {
	zip := ZipName("0.3.0")
	base := DownloadPrefix + "v0.3.0/"
	both := assetsBody("v0.3.0", [2]string{zip, base + zip}, [2]string{zip + ".sig", base + zip + ".sig"})
	other := "https://evil.example/"
	oldBase := DownloadPrefix + "v0.1.0/"
	cases := []struct {
		name, current, body string
		installable         bool
	}{
		{"zip and signature", "0.2.0+abc1234", both, true},
		{"already current", "0.3.0", both, false},
		{"no signature", "0.2.0", assetsBody("v0.3.0", [2]string{zip, base + zip}), false},
		{"no zip", "0.2.0", assetsBody("v0.3.0", [2]string{zip + ".sig", base + zip + ".sig"}), false},
		{"the wrong file name", "0.2.0", assetsBody("v0.3.0", [2]string{"other.zip", base + "other.zip"}, [2]string{"other.zip.sig", base + "other.zip.sig"}), false},
		{"an address on another host", "0.2.0", assetsBody("v0.3.0", [2]string{zip, other + zip}, [2]string{zip + ".sig", other + zip + ".sig"}), false},
		{"an address for another release", "0.2.0", assetsBody("v0.3.0", [2]string{zip, oldBase + zip}, [2]string{zip + ".sig", oldBase + zip + ".sig"}), false},
		{"a tag with a suffix is never installed", "0.2.0", assetsBody("v0.3.0-rc.1", [2]string{zip, base + zip}, [2]string{zip + ".sig", base + zip + ".sig"}), false},
	}
	for _, c := range cases {
		r, err := Check(t.Context(), http.DefaultClient, serve(t, 200, c.body), c.current)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if r.Installable() != c.installable {
			t.Errorf("%s: Installable = %v, want %v (%+v)", c.name, r.Installable(), c.installable, r)
		}
	}
}

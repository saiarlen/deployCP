package hostops

import (
	"strings"
	"testing"
)

func TestServedSubfolder(t *testing.T) {
	ref := SiteRef{ID: 7, Domain: "static.test"}
	for _, path := range []string{"", "public", "build-v2.1/web_dist"} {
		edit := SiteEdit{SiteRef: ref, Enabled: true, PublicSubpath: path}
		if err := edit.validate("site-edit"); err != nil {
			t.Fatal(path, err)
		}
		site := siteRecord{SiteRef: ref, Kind: "php", PublicSubpath: path, PendingTLS: []string{"alias.test"}}
		root := ref.Home() + "/htdocs"
		if path != "" {
			root += "/" + path
			if edit.validate("site-limit") == nil {
				t.Fatal("unrelated action accepted a new document root")
			}
		}
		conf := site.nginx()
		if strings.Count(conf, "root "+root+";\n disable_symlinks on;") != 2 ||
			strings.Count(conf, "root /var/lib/deploycp/acme;") != 2 {
			t.Fatal(conf)
		}
	}
	for _, path := range []string{"/public", "../other", "foo/../public", ".git", "a/.env", "a//b", "a/", "a\\b", "$uri", "public;include", "a\nb", strings.Repeat("a", 256)} {
		if (SiteEdit{SiteRef: ref, PublicSubpath: path}).validate("site-edit") == nil {
			t.Errorf("accepted invalid public subfolder %q", path)
		}
	}
}

package webpolicy

import (
	"fmt"
	"strings"
	"testing"
)

func TestIPAccess(t *testing.T) {
	for _, tc := range [][2]string{{"public", "127.0.0.1"}, {"", ""}, {"allow", " "}, {"allow", "0.0.0.0/0"}, {"allow", "::/0"}, {"block", "192.0.2.1/24"}, {"block", "::ffff:192.0.2.3"}, {"allow", "fe80::1%eth0"}, {"allow", "localhost"}, {"allow", "1.2.3.4; deny all"}, {"allow", "1.2.3.4\n1.2.3.4/32"}, {"block", "::1\n0::1"}} {
		if _, e := ParseIPAccess(tc[0], tc[1]); e == nil {
			t.Errorf("accepted %v", tc)
		}
	}
	public, e := ParseIPAccess("public", "")
	if e != nil || public.Mode() != "public" || !public.Valid() {
		t.Fatal(public, e)
	}
	allow, e := ParseIPAccess("allow", "192.0.2.1/32\r\n2001:0DB8::/48\n")
	if e != nil || !allow.Valid() || strings.Join(allow.IPs, ",") != "192.0.2.1,2001:db8::/48" {
		t.Fatal(allow, e)
	}
	block := allow
	block.AllowOnly = false
	if block.Mode() != "block" || block.Revision() == allow.Revision() {
		t.Fatal("mode lost")
	}
	var lines []string
	for i := 1; i <= 129; i++ {
		lines = append(lines, fmt.Sprintf("10.1.1.%d", i))
	}
	if _, e = ParseIPAccess("block", strings.Join(lines[:128], "\n")); e != nil {
		t.Fatal(e)
	}
	if _, e = ParseIPAccess("allow", strings.Join(lines, "\n")); e == nil {
		t.Fatal("unbounded")
	}
}

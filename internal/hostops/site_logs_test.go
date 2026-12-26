package hostops

import (
	"crypto/rand"
	"strings"
	"testing"
)

func TestSiteLogRequests(t *testing.T) {
	ref := SiteRef{ID: 4, Domain: "site.test"}
	for _, op := range []string{"site-journal", "site-error", "site-access", "site-unit", "site-vhost"} {
		r := Request{Operation: op, Log: &ref, Lines: 1000}
		if r.validate() != nil {
			t.Fatalf("refused %s", op)
		}
		for _, change := range []func(*Request){
			func(r *Request) { r.Log = nil },
			func(r *Request) { r.Log = &SiteRef{ID: 4, Domain: "../site.test"} },
			func(r *Request) { r.Lines = 1001 },
			func(r *Request) { r.Lines = 0 },
			func(r *Request) { r.Unit = "nginx" },
			func(r *Request) { r.Operation = "logs" },
			func(r *Request) { r.Repair = &ref },
		} {
			v := r
			change(&v)
			if v.validate() == nil {
				t.Fatalf("accepted invalid request %+v", v)
			}
		}
	}
	s := siteRecord{SiteRef: ref, Kind: "static"}
	old := s.nginx()
	if strings.Contains(old, siteLogDir) {
		t.Fatal("existing config changed")
	}
	s.LogID = rand.Text()
	config := s.nginx()
	for _, kind := range []string{"access", "error"} {
		if !strings.Contains(config, kind+"_log "+siteLogDir+"/dcp-4-"+s.LogID+"-"+kind+".log;") {
			t.Fatal(config)
		}
	}
	s.LogID = "../../bad"
	if s.nginx() != old {
		t.Fatal("accepted invalid log identifier")
	}
}

func TestSiteLogTail(t *testing.T) {
	for _, tc := range []struct {
		data  string
		lines int
		want  string
	}{
		{"one\ntwo\n", 1, "two\n"},
		{"one\ntwo", 1, "two"},
		{"one\n\nthree\n", 2, "\nthree\n"},
		{"", 1, ""},
		{"one", 1000, "one"},
		{strings.Repeat("a", 2*maxOutput), 2, strings.Repeat("a", maxOutput)},
	} {
		got, err := siteLogTail(strings.NewReader(tc.data), int64(len(tc.data)), tc.lines)
		if err != nil || got != tc.want {
			t.Fatalf("got %d bytes, want %d, err %v", len(got), len(tc.want), err)
		}
	}
}

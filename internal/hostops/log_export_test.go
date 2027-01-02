package hostops

import (
	"deploycp/internal/utils"
	"testing"
)

func TestLogExportChecks(t *testing.T) {
	ref := SiteRef{ID: 12, Domain: "studio.test"}
	period := utils.LogWindow{Zone: "UTC", Since: 1, Until: 2}
	for _, r := range []Request{{Operation: "logs", Unit: "nginx"}, {Operation: "site-custom-log", Log: &ref, LogName: "worker.log"}, {Operation: "site-journal", Log: &ref}, {Operation: "site-access", Log: &ref}} {
		r.LogExport = &period
		if !r.needsDescriptor() || r.validate() != nil {
			t.Fatal(r.Operation)
		}
		r.Lines = 1
		if r.validate() == nil {
			t.Fatal("accepted preview length")
		}
	}
	for _, r := range []Request{{Operation: "restart", Unit: "nginx"}, {Operation: "site-custom-log", Log: &ref, LogName: "../worker.log"}, {Operation: "site-vhost", Log: &ref}, {Operation: "site-access"}, {Operation: "logs", Unit: "bad unit"}} {
		r.LogExport = &period
		if r.validate() == nil {
			t.Fatal("accepted", r.Operation)
		}
	}
}

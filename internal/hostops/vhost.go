package hostops

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"deploycp/internal/webpolicy"
)

// Keep previous editable policies with the owned record. Replaying generated
// files would also restore obsolete domains, upstreams and security settings.
type VhostRevision struct {
	Text  string
	At    time.Time
	Actor uint
}

type VhostView struct {
	Text, Config, Version string
	History               []VhostRevision
	RoutesPaused          bool
}

func (s siteRecord) draft() webpolicy.VhostDraft {
	limit := s.Limit
	if limit == "" {
		limit = webpolicy.DefaultClientMaxBodySize
	}
	return webpolicy.VhostDraft{Limit: limit, Basic: s.Directives, Extra: s.Extra}
}

func (s siteRecord) vhostVersion() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.encode())))
}

func (s siteRecord) checkedDraft() (webpolicy.VhostDraft, error) {
	d := s.draft()
	parsed, err := webpolicy.ParseVhost(d.Text(), s.Kind)
	if err != nil || parsed.Basic != d.Basic || parsed.Extra != d.Extra || parsed.Limit != d.Limit {
		return parsed, denied
	}
	return parsed, nil
}

func (s siteRecord) remember(next *siteRecord, actor uint) {
	prior := VhostRevision{Text: s.draft().Text(), At: s.VhostAt, Actor: s.VhostActor}
	if prior.Text == next.draft().Text() {
		return
	}
	next.History = append([]VhostRevision{prior}, s.History[:min(len(s.History), 4)]...)
	next.VhostAt = time.Now().UTC()
	next.VhostActor = actor
}

// A test never replaces an enabled vhost. Check the running installation's
// files plus an isolated candidate. The actual combined tree is tested again
// by reloadWeb before a save can reload Nginx.
func (s siteRecord) testVhost(ctx context.Context) error {
	if checkWeb(ctx) != nil {
		return denied
	}
	if err := testCandidate(ctx, s.nginx()); err != nil {
		return err
	}
	// Maintenance and detached runtimes can suppress custom locations.
	// Check the serving form too, using a copy that is never published.
	if s.routesPaused() {
		s.Disabled = false
		if s.Kind == "docker" {
			s.ContainerProxy = true
		} else if s.Kind != "static" && s.Kind != "php" && s.Port == 0 {
			s.Port = 1 // Syntax-only loopback target. nginx -t makes no connection.
		}
		return testCandidate(ctx, s.nginx())
	}
	return nil
}

func (s siteRecord) routesPaused() bool {
	return s.Disabled || (s.Kind != "php" && s.Kind != "static" && s.Port == 0 && !s.ContainerProxy)
}

func testCandidate(ctx context.Context, config string) error {
	file, err := os.CreateTemp("/etc/nginx", ".dcp-test-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString("include /etc/nginx/modules-enabled/*.conf;\ninclude /usr/share/nginx/modules/*.conf;\nevents {}\nhttp {\n" + config + "\n}\n")
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return denied
	}
	return checkWeb(ctx, "-c", file.Name())
}

func checkWeb(ctx context.Context, args ...string) error {
	out, err := command(ctx, "/usr/sbin/nginx", append([]string{"-t"}, args...)...).CombinedOutput()
	if err != nil || strings.Contains(string(out), "conflicting server name") {
		return denied
	}
	return nil
}

func (s siteRecord) vhostView() string {
	data, _ := json.Marshal(VhostView{Text: s.draft().Text(), Config: s.nginx(), Version: s.vhostVersion(), History: s.History, RoutesPaused: s.routesPaused()})
	return string(data)
}

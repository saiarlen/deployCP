package hostops

import (
	"context"
	"deploycp/internal/panelidentity"
	"fmt"
	"os"
	"os/user"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const PanelSocket = panelidentity.ProxySocket
const panelRecord = recordsDir + "/panel-domain"
const panelVhost = enabled + "/deploycp-control.conf"

type PanelDomain struct{ Previous, Domain string }

func (d PanelDomain) validate(op string) error {
	if op != "panel-domain" || d.Previous == "" && d.Domain == "" {
		return denied
	}
	for _, name := range []string{d.Previous, d.Domain} {
		if name != "" && (len(name) > 120 || !dnsName.MatchString(name)) {
			return denied
		}
	}
	return nil
}

func panelProxyReady() bool {
	st, err := os.Lstat(PanelSocket)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return false
	}
	uid := st.Sys().(*syscall.Stat_t).Uid
	dir, err := os.Lstat("/run/deploycp/ingress")
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0711 || dir.Sys().(*syscall.Stat_t).Uid != uid {
		return false
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	return err == nil && uid != 0 && regexp.MustCompile("^deploycp-web(-[a-f0-9]{8})?$").MatchString(u.Username)
}

func panelConfig(name string, challenge bool) string {
	if name == "" {
		return ""
	}
	action := "return 404;"
	if !challenge {
		action = "return 301 https://" + name + "$request_uri;"
	}
	http := fmt.Sprintf(`server {
 listen 80;
 server_name %s;
 if ($host != %s) { return 444; }
 location ^~ /.well-known/acme-challenge/ { root %s; }
 location / { %s }
}
`, name, name, acmeRoot, action)
	if challenge {
		return http
	}
	dir := recordsDir + "/acme/live/panel-" + name
	return http + fmt.Sprintf(`server {
 listen 443 ssl;
 server_name %s;
 if ($host != %s) { return 444; }
 ssl_certificate %s/fullchain.pem;
 ssl_certificate_key %s/privkey.pem;
 location / {
  proxy_pass http://unix:%s:;
  proxy_http_version 1.1;
  proxy_set_header Host %s;
  proxy_set_header X-Real-IP $remote_addr;
  proxy_set_header X-Forwarded-For $remote_addr;
  proxy_set_header X-Forwarded-Proto https;
  proxy_set_header X-Forwarded-Host %s;
  proxy_set_header X-Forwarded-Port 443;
  proxy_set_header Forwarded "";
  proxy_read_timeout 240s;
 }
}
`, name, name, dir, dir, PanelSocket, name, name)
}

// Keep the current hostname active during ACME validation. No proxy to a
// user-selected port, no edits to .env and no shared website lineage.
func (d PanelDomain) apply(ctx context.Context) error {
	return withRegistry(func() error {
		if trustedParent(panelVhost) != nil {
			return denied
		}
		old := panelConfig(d.Previous, false)
		if d.Previous == "" {
			for _, path := range []string{panelRecord, panelVhost} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					return denied
				}
			}
		} else if !matchesConfig(panelRecord, d.Previous+"\n", false) || !matchesConfig(panelVhost, old, false) {
			return denied
		}
		if d.Domain != "" && (!siteNameAvailable(d.Domain) || !panelProxyReady()) {
			return denied
		}
		restore := func() {
			if old == "" {
				_ = os.Remove(panelVhost)
			} else if replaceFile(panelVhost, old, 0644) != nil {
				return
			}
			rollback(func(c context.Context) { _ = reloadWeb(c) })
		}
		if d.Domain == "" {
			if err := os.Remove(panelVhost); err != nil {
				return err
			}
			if reloadWeb(ctx) != nil || os.Remove(panelRecord) != nil {
				restore()
				return denied
			}
			return nil
		}
		if d.Domain != d.Previous {
			staged := old + panelConfig(d.Domain, true)
			var err error
			if old == "" {
				err = publish(panelVhost, staged, 0644, 0)
			} else {
				err = replaceFile(panelVhost, staged, 0644)
			}
			if err != nil {
				return err
			}
			if reloadWeb(ctx) != nil {
				restore()
				return denied
			}
		}
		cert := Certificate{SiteRef: SiteRef{Domain: d.Domain}}
		var err error
		cert.PEM, cert.Key, err = cert.issueNamed(ctx, "panel-"+d.Domain, nil)
		if err != nil {
			restore()
			return denied
		}
		if _, err = cert.verify(time.Now()); err != nil || replaceFile(panelVhost, panelConfig(d.Domain, false), 0644) != nil || reloadWeb(ctx) != nil {
			restore()
			return denied
		}
		if old == "" {
			err = publish(panelRecord, d.Domain+"\n", 0600, 0)
		} else {
			err = replaceFile(panelRecord, d.Domain+"\n", 0600)
		}
		if err != nil {
			restore()
		}
		return err
	})
}

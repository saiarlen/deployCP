package hostops

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The existing primary is always identified by the worker registry. A stale
// controller cannot replace the alias set or promote an alias to primary.
type Alias struct {
	SiteRef
	DomainName string
	Previous   []string
}

func (a Alias) validate(op string) error {
	if !a.valid() || (op != "alias-add" && op != "alias-remove") || len(a.Previous) > 64 {
		return denied
	}
	prev := ""
	for _, name := range a.Previous {
		if !validAlias(name, a.Domain) || name <= prev {
			return denied
		}
		prev = name
	}
	if !validAlias(a.DomainName, a.Domain) || slices.Contains(a.Previous, a.DomainName) != (op == "alias-remove") || op == "alias-add" && len(a.Previous) == 64 {
		return denied
	}
	return nil
}

func validAlias(name, primary string) bool {
	return name != primary && len(name) <= 120 && dnsName.MatchString(name)
}

// Also refuse collisions with a managed site whose vhost needs repair.
func nameAvailable(name string) bool {
	if value, err := os.ReadFile(panelRecord); err == nil {
		if strings.TrimSpace(string(value)) == name {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	return siteNameAvailable(name)
}

func siteNameAvailable(name string) bool {
	return recordsAllow(func(s siteRecord) bool {
		return s.Domain != name && !slices.Contains(s.Aliases, name)
	})
}

func recordsAllow(check func(siteRecord) bool) bool {
	files, err := filepath.Glob(recordsDir + "/dcp-*.json")
	if err != nil {
		return false
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		var other siteRecord
		if err != nil || json.Unmarshal(data, &other) != nil || !check(other) {
			return false
		}
	}
	return true
}

func (a Alias) apply(ctx context.Context, op string) response {
	err := withRegistry(func() error {
		s, err := a.SiteRef.load()
		if err != nil || s.Cache != nil || !slices.Equal(a.Previous, s.Aliases) {
			return denied
		}
		next := s
		next.Aliases = slices.Clone(s.Aliases)
		if op == "alias-remove" {
			next.Aliases = slices.DeleteFunc(next.Aliases, func(v string) bool { return v == a.DomainName })
			next.PendingTLS = slices.DeleteFunc(slices.Clone(s.PendingTLS), func(v string) bool { return v == a.DomainName })
		} else {
			if !nameAvailable(a.DomainName) {
				return denied
			}
			next.Aliases = append(next.Aliases, a.DomainName)
			slices.Sort(next.Aliases)
			if s.TLS != "" {
				cert, err := os.ReadFile(s.TLS + "/fullchain.pem")
				if err != nil {
					return err
				}
				block, _ := pem.Decode(cert)
				if block == nil {
					return denied
				}
				leaf, err := x509.ParseCertificate(block.Bytes)
				if err != nil {
					return err
				}
				if leaf.VerifyHostname(a.DomainName) != nil {
					next.PendingTLS = append(slices.Clone(s.PendingTLS), a.DomainName)
					slices.Sort(next.PendingTLS)
				}
			}
		}
		return s.change(ctx, next)
	})
	return response{Failed: err != nil}
}

func (s siteRecord) serverNames() string {
	names := []string{s.Domain}
	for _, a := range s.Aliases {
		if !slices.Contains(s.PendingTLS, a) {
			names = append(names, a)
		}
	}
	return strings.Join(names, " ")
}

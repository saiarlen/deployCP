package hostops

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"time"
)

// Certificate requests identify a platform. They never supply paths, helper
// flags, hooks, or the location of an existing key.
type Certificate struct {
	SiteRef
	PEM, Key string
}
type CertificateInfo struct {
	Dir, Issuer   string
	Before, After time.Time
}

func (c Certificate) validate(op string) error {
	if !c.valid() {
		return denied
	}
	if op == "tls-import" {
		if len(c.PEM) > 0 && len(c.PEM) <= 24576 && len(c.Key) > 0 && len(c.Key) <= 12288 {
			return nil
		}
		return denied
	}
	if c.PEM != "" || c.Key != "" {
		return denied
	}
	switch op {
	case "tls-self", "tls-issue", "tls-renew", "tls-delete":
		return nil
	}
	return denied
}
func selfSigned(domain string, aliases ...string) (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	leaf := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: domain}, DNSNames: append([]string{domain}, aliases...), NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, key.Public(), key)
	if err != nil {
		return "", "", err
	}
	data, err := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: data})), err
}
func (c Certificate) verify(now time.Time) (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair([]byte(c.PEM), []byte(c.Key))
	if err != nil {
		return nil, denied
	}
	var leaf, prev *x509.Certificate
	for _, raw := range pair.Certificate {
		item, err := x509.ParseCertificate(raw)
		if err != nil || now.Before(item.NotBefore) || !now.Before(item.NotAfter) {
			return nil, denied
		}
		if prev == nil {
			if item.VerifyHostname(c.Domain) != nil {
				return nil, denied
			}
			leaf = item
		} else if prev.CheckSignatureFrom(item) != nil {
			return nil, denied
		}
		prev = item
	}
	return leaf, nil
}

const acmeRoot = "/var/lib/deploycp/acme"

func (c Certificate) issue(ctx context.Context, aliases []string) (string, string, error) {
	// Use a stable lineage per exact set. Removing an alias must not
	// require authorizing the removed domain during the next renewal.
	lineage := c.name()
	if len(aliases) > 0 {
		sum := sha256.Sum256([]byte(c.Domain + "\n" + strings.Join(aliases, "\n")))
		lineage += "-san-" + hex.EncodeToString(sum[:16])
	}
	return c.issueNamed(ctx, lineage, aliases)
}
func (c Certificate) issueNamed(ctx context.Context, lineage string, aliases []string) (string, string, error) {
	if err := os.Mkdir(acmeRoot, 0755); err != nil && !os.IsExist(err) {
		return "", "", err
	}
	if rootDir(acmeRoot) != nil {
		return "", "", denied
	}
	// Use a dedicated lineage. Never select an existing installation's
	// certbot renewal settings or edit a running nginx configuration.
	dir := recordsDir + "/acme"
	cmd := command(ctx, "/usr/bin/certbot", "certonly", "--webroot", "-w", acmeRoot, "--config-dir", dir, "--work-dir", dir+"-work", "--logs-dir", dir+"-logs", "--non-interactive", "--agree-tos", "--register-unsafely-without-email", "--no-directory-hooks", "--keep-until-expiring", "--cert-name", lineage, "-d", c.Domain)
	for _, alias := range aliases {
		cmd.Args = append(cmd.Args, "-d", alias)
	}
	if err := cmd.Run(); err != nil {
		return "", "", denied
	}
	path := dir + "/live/" + lineage
	cert, e := os.ReadFile(path + "/fullchain.pem")
	key, k := os.ReadFile(path + "/privkey.pem")
	if e != nil || k != nil {
		return "", "", denied
	}
	return string(cert), string(key), nil
}
func (c Certificate) apply(ctx context.Context, op string) response {
	var info CertificateInfo
	err := withRegistry(func() error {
		s, err := c.SiteRef.load()
		if err != nil {
			return err
		}
		next := s
		next.PendingTLS = nil
		if op == "tls-delete" {
			if s.TLS == "" {
				return denied
			}
			next.TLS = ""
		} else {
			switch op {
			case "tls-self":
				info.Issuer = "Self-Signed"
				c.PEM, c.Key, err = selfSigned(c.Domain, s.Aliases...)
			case "tls-import":
				info.Issuer = "Imported"
			case "tls-renew", "tls-issue":
				if op == "tls-renew" && (s.TLS == "" || !strings.HasPrefix(s.TLS, recordsDir+"/"+s.name()+"-le-")) {
					return denied
				}
				info.Issuer = "Let's Encrypt"
				c.PEM, c.Key, err = c.issue(ctx, s.Aliases)
			}
			if err != nil {
				return err
			}
			leaf, err := c.verify(time.Now())
			if err != nil {
				return err
			}
			for _, name := range s.Aliases {
				if leaf.VerifyHostname(name) != nil {
					return denied
				}
			}
			prefix := s.name() + "-tls-"
			if info.Issuer == "Let's Encrypt" {
				prefix = s.name() + "-le-"
			}
			dir, err := os.MkdirTemp(recordsDir, prefix)
			if err != nil {
				return err
			}
			if publish(dir+"/fullchain.pem", c.PEM, 0600, 0) != nil || publish(dir+"/privkey.pem", c.Key, 0600, 0) != nil {
				_ = os.RemoveAll(dir)
				return denied
			}
			info.Dir = dir
			info.Before = leaf.NotBefore
			info.After = leaf.NotAfter
			next.TLS = dir
		}
		if err = s.change(ctx, next); err != nil {
			if next.TLS != "" {
				_ = os.RemoveAll(next.TLS)
			}
			return err
		}
		if s.TLS != "" {
			_ = os.Remove(s.TLS + "/privkey.pem")
			_ = os.Remove(s.TLS + "/fullchain.pem")
			_ = os.Remove(s.TLS)
		}
		return nil
	})
	data, _ := json.Marshal(info)
	return response{Output: string(data), Failed: err != nil}
}

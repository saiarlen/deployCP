package hostops

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"time"

	"golang.org/x/crypto/acme"
)

// Distribution Certbot packages may predate IP identifiers. Use the Go
// ACME client only for the panel IP, with a separate persistent account.
func issuePanelIP(ctx context.Context, ip string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 140*time.Second)
	defer cancel()
	const account = recordsDir + "/panel-acme-account.der"
	raw, e := os.ReadFile(account)
	if os.IsNotExist(e) {
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return nil, nil, e
		}
		raw, e = x509.MarshalECPrivateKey(k)
		if e != nil || publish(account, string(raw), 0600, 0) != nil {
			return nil, nil, denied
		}
	} else if e != nil {
		return nil, nil, e
	}
	key, e := x509.ParseECPrivateKey(raw)
	if e != nil {
		return nil, nil, e
	}
	client := &acme.Client{Key: key, DirectoryURL: acme.LetsEncryptURL}
	if _, e = client.Register(ctx, &acme.Account{}, acme.AcceptTOS); e != nil && !errors.Is(e, acme.ErrAccountAlreadyExists) {
		return nil, nil, e
	}
	order, e := client.AuthorizeOrder(ctx, acme.IPIDs(ip), acme.WithOrderIssuanceProfile("shortlived"))
	if e != nil {
		return nil, nil, e
	}
	for _, url := range order.AuthzURLs {
		auth, e := client.GetAuthorization(ctx, url)
		if e != nil || auth.Identifier.Type != "ip" || auth.Identifier.Value != ip {
			return nil, nil, denied
		}
		if auth.Status == acme.StatusValid {
			continue
		}
		if err := serveIPChallenge(ctx, client, auth); err != nil {
			return nil, nil, err
		}
	}
	ready, e := client.WaitOrder(ctx, order.URI)
	if e != nil {
		return nil, nil, e
	}
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return nil, nil, e
	}
	csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{IPAddresses: []net.IP{net.ParseIP(ip)}}, k)
	if e != nil {
		return nil, nil, e
	}
	chain, _, e := client.CreateOrderCert(ctx, ready.FinalizeURL, csr, true)
	if e != nil {
		return nil, nil, e
	}
	var cert []byte
	for _, der := range chain {
		cert = append(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	priv, e := x509.MarshalECPrivateKey(k)
	if e != nil {
		return nil, nil, e
	}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: priv}), nil
}

func serveIPChallenge(ctx context.Context, c *acme.Client, auth *acme.Authorization) error {
	const webroot = acmeRoot + "/.well-known/acme-challenge"
	for _, path := range []string{acmeRoot, acmeRoot + "/.well-known", webroot} {
		if e := os.Mkdir(path, 0755); e != nil && !os.IsExist(e) {
			return e
		}
		if rootDir(path) != nil {
			return denied
		}
	}
	for _, ch := range auth.Challenges {
		if ch.Type != "http-01" || !regexp.MustCompile("^[A-Za-z0-9_-]{16,128}$").MatchString(ch.Token) {
			continue
		}
		body, e := c.HTTP01ChallengeResponse(ch.Token)
		path := webroot + "/" + ch.Token
		if e != nil || publish(path, body, 0644, 0) != nil {
			return denied
		}
		defer os.Remove(path)
		// nginx reload is asynchronous. Verify the exact challenge on the
		// IPv4 vhost before asking the CA to spend a validation attempt.
		if !challengeReady(ctx, auth.Identifier.Value, ch.Token, body) {
			return denied
		}
		if _, e = c.Accept(ctx, ch); e != nil {
			return e
		}
		_, e = c.WaitAuthorization(ctx, auth.URI)
		return e
	}
	return denied
}

func challengeReady(ctx context.Context, ip, token, answer string) bool {
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return stablePanelResponse(ctx, func(ctx context.Context) bool {
		req, e := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/.well-known/acme-challenge/"+token, nil)
		if e != nil {
			return false
		}
		req.Host = ip
		res, e := client.Do(req)
		if e == nil {
			b, e := io.ReadAll(io.LimitReader(res.Body, 4096))
			res.Body.Close()
			return e == nil && res.StatusCode == 200 && string(b) == answer
		}
		return false
	})
}

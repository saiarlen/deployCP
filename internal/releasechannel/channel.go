// Package releasechannel verifies the public update policy signed offline by
// the recovery key. The online release key can sign packages, never policies.
package releasechannel

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const MaxSize = 8192
const Domain = "deploycp/release-channel/v1\n"
const Asset = "deploycp-channel.json"

type Policy struct {
	Generation uint64 `json:"generation"`
	Repository string `json:"repository"`
	Minimum    string `json:"minimum_version"`
	Expires    string `json:"expires"`
	PublicKey  string `json:"release_public_key"`
}
type Document struct {
	Policy    Policy `json:"policy"`
	Signature []byte `json:"signature"`
}

var repo = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?/[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$`)
var tag = regexp.MustCompile(`^v(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func Stable(s string) bool { return tag.MatchString(s) }

func Newer(target, current string) bool {
	a, b := tag.FindStringSubmatch(target), tag.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func Public(data []byte) (*rsa.PublicKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 || !bytes.Equal(data, pem.EncodeToMemory(block)) || len(block.Headers) != 0 {
		return nil, errors.New("expected one canonical public PEM")
	}
	raw, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := raw.(*rsa.PublicKey)
	if !ok || key.N.BitLen() < 3072 || key.N.BitLen() > 8192 || key.E != 65537 {
		return nil, errors.New("expected a 3072–8192 bit RSA public key")
	}
	return key, nil
}

func (p Policy) Digest() [32]byte {
	b, _ := json.Marshal(p)
	return sha256.Sum256(append([]byte(Domain), b...))
}

func (p Policy) Live(now time.Time) error {
	expiry, err := time.Parse(time.RFC3339, p.Expires)
	if err != nil || !expiry.After(now) {
		return errors.New("release channel expired, obtain a newer recovery-signed channel")
	}
	return nil
}

func (p Policy) Allows(target, current string) bool {
	return Newer(target, current) && !Newer(p.Minimum, target)
}

func (p Policy) URL() string {
	return "https://github.com/" + p.Repository + "/releases/latest/download/" + Asset
}

func Verify(data, root []byte) (Policy, error) {
	var doc Document
	if len(data) > MaxSize || json.Unmarshal(data, &doc) != nil {
		return Policy{}, errors.New("invalid release channel")
	}
	canonical, _ := json.Marshal(doc)
	if !bytes.Equal(bytes.TrimSpace(data), canonical) {
		return Policy{}, errors.New("noncanonical release channel")
	}
	recovery, err := Public(root)
	if err != nil {
		return Policy{}, err
	}
	p := doc.Policy
	digest := p.Digest()
	if err = rsa.VerifyPKCS1v15(recovery, crypto.SHA256, digest[:], doc.Signature); err != nil {
		return Policy{}, errors.New("invalid recovery signature")
	}
	if p.Generation == 0 || !repo.MatchString(p.Repository) || strings.Contains(p.Repository, "..") || strings.HasSuffix(p.Repository, ".") || !Stable(p.Minimum) {
		return Policy{}, errors.New("invalid release channel fields")
	}
	if _, err = time.Parse(time.RFC3339, p.Expires); err != nil {
		return Policy{}, err
	}
	release, err := Public([]byte(p.PublicKey))
	if err != nil || release.N.Cmp(recovery.N) == 0 {
		return Policy{}, errors.New("invalid or reused release public key")
	}
	return p, nil
}

func (p Policy) Accept(next Policy, now time.Time) error {
	if err := next.Live(now); err != nil {
		return err
	}
	if next.Generation < p.Generation || next.Generation == p.Generation && next != p || Newer(p.Minimum, next.Minimum) {
		return fmt.Errorf("refusing rollback or conflicting release channel (current generation %d)", p.Generation)
	}
	return nil
}

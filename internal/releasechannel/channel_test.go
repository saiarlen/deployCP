package releasechannel

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"testing"
	"time"
)

func TestSignedPolicy(t *testing.T) {
	// A disposable authority signs the examples. The release key is public.
	release, err := os.ReadFile("../../scripts/linux/recovery-public.pem")
	if err != nil {
		t.Fatal(err)
	}
	authority, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&authority.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	root := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	sign := func(p Policy) []byte {
		digest := p.Digest()
		sig, err := rsa.SignPKCS1v15(rand.Reader, authority, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(Document{Policy: p, Signature: sig})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	p := Policy{4, "owner/project", "v1.2.9", "2099-01-01T00:00:00Z", string(release)}
	valid := sign(p)
	if got, err := Verify(valid, root); err != nil || got != p {
		t.Fatalf("valid policy: %v", err)
	}
	if _, err := Verify(valid, release); err == nil {
		t.Fatal("untrusted authority")
	}
	for _, bad := range [][]byte{
		bytes.Replace(valid, []byte("owner/"), []byte("other/"), 1),
		bytes.Replace(valid, []byte("{"), []byte("{\"policy\":{},"), 1),
		append(valid, bytes.Repeat([]byte(" "), MaxSize)...),
		valid[:len(valid)-1],
	} {
		if _, err := Verify(bad, root); err == nil {
			t.Fatal("invalid encoding or signature accepted")
		}
	}
	for _, name := range []string{"https://example.org/a/b", "a/../b", "-a/b", "owner/repo?x", "owner/repo#", "a/b/c", "a/..", "a/b\n"} {
		bad := p
		bad.Repository = name
		if _, err := Verify(sign(bad), root); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, pub := range []string{string(root), string(release) + string(root), ""} {
		bad := p
		bad.PublicKey = pub
		if _, err := Verify(sign(bad), root); err == nil {
			t.Fatal("unsafe release key accepted")
		}
	}
}

func TestMigrationAndExpiry(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	p := Policy{Generation: 2, Repository: "owner/repo", Minimum: "v1.2.9", Expires: "2030-01-01T00:00:00Z"}
	if p.Accept(p, now) == nil || p.Accept(p, now.Add(-time.Second)) != nil {
		t.Fatal("expiry boundary")
	}
	next := p
	next.Generation = 9
	next.Expires = "2032-01-01T00:00:00Z"
	next.Repository = "other/new"
	next.Minimum = "v1.2.10"
	if p.Accept(next, now) != nil || next.Accept(next, now) != nil {
		t.Fatal("refresh from expired channel or idempotent refresh")
	}
	for _, n := range []uint64{1, 2, 10} {
		bad := next
		bad.Generation = n
		if n == 10 {
			bad.Minimum = "v1.2.8"
		}
		if p.Accept(bad, now) == nil {
			t.Errorf("accepted generation %d", n)
		}
	}
	if !next.Allows("v1.2.10", "v1.2.8") || next.Allows("v1.2.9", "v1.2.8") || next.Allows("v1.2.10", "v1.2.10") || next.Allows("v1.2.11-rc1", "v1.2.8") {
		t.Fatal("target version gate")
	}
}

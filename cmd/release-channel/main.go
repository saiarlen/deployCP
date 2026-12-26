// Maintainer-only. The recovery private key is never part of a package or CI job.
package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	rc "deploycp/internal/releasechannel"
)

const dir = "scripts/linux/"

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func read(path string) []byte { b, err := os.ReadFile(path); must(err); return b }

func main() {
	log.SetFlags(0)
	var p rc.Policy
	key := flag.String("sign", "", "offline recovery private PEM path")
	pub := flag.String("public", "", "new release public PEM path")
	flag.Uint64Var(&p.Generation, "generation", 0, "increasing policy generation")
	flag.StringVar(&p.Repository, "repo", "", "owner/repository")
	flag.StringVar(&p.Minimum, "minimum", "", "lowest acceptable release tag")
	flag.StringVar(&p.Expires, "expires", "", "RFC3339 expiration, UTC")
	sync := flag.Bool("sync", false, "update installer from a verified public channel")
	flag.Parse()
	root := read(dir + "recovery-public.pem")
	if *key != "" {
		info, err := os.Lstat(*key)
		must(err)
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			log.Fatal("recovery key must be a private regular file")
		}
		block, _ := pem.Decode(read(*key))
		if block == nil {
			log.Fatal("invalid recovery key")
		}
		raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		must(err)
		priv, ok := raw.(*rsa.PrivateKey)
		if !ok {
			log.Fatal("expected RSA recovery key")
		}
		p.PublicKey = string(read(*pub))
		d := p.Digest()
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, d[:])
		must(err)
		data, err := json.Marshal(rc.Document{Policy: p, Signature: sig})
		must(err)
		_, err = rc.Verify(data, root)
		must(err)
		must(p.Live(time.Now()))
		if old, err := os.ReadFile(dir + rc.Asset); err == nil {
			current, err := rc.Verify(old, root)
			must(err)
			must(current.Accept(p, time.Now()))
			if p.Generation == current.Generation {
				log.Fatal("use a new generation")
			}
		} else if !os.IsNotExist(err) {
			log.Fatal(err)
		}
		fmt.Println(string(data))
		return
	}
	p, err := rc.Verify(read(dir+rc.Asset), root)
	must(err)
	must(p.Live(time.Now()))
	path := dir + "install-remote.sh"
	src := read(path)
	updated := regexp.MustCompile("(?s)-----BEGIN PUBLIC KEY-----.*?-----END PUBLIC KEY-----").ReplaceAllLiteral(src, []byte(strings.TrimSpace(p.PublicKey)))
	updated = regexp.MustCompile(`(?m)^REPO=.*$`).ReplaceAllLiteral(updated, []byte("REPO=\""+p.Repository+"\""))
	updated = regexp.MustCompile(`(?m)^RECOVERY_SHA256=.*$`).ReplaceAllLiteral(updated, []byte(fmt.Sprintf("RECOVERY_SHA256=\"%x\"", sha256.Sum256(root))))
	if *sync {
		must(os.WriteFile(path, updated, 0755))
		return
	}
	if !bytes.Equal(src, updated) || !bytes.Contains(src, []byte(p.PublicKey)) {
		log.Fatal("run go run ./cmd/release-channel -sync to update installer")
	}
	if v := os.Getenv("GITHUB_REF_NAME"); os.Getenv("GITHUB_REF_TYPE") == "tag" && (!rc.Stable(v) || rc.Newer(p.Minimum, v)) {
		log.Fatal("tag must be stable and meet signed minimum")
	}
	if dest := os.Getenv("GITHUB_REPOSITORY"); dest != "" && !strings.EqualFold(dest, p.Repository) && os.Getenv("GITHUB_REF_TYPE") == "tag" {
		log.Fatal("release repository differs from signed channel")
	}
	fmt.Printf("Release channel %d: %s, minimum %s, expires %s\n", p.Generation, p.Repository, p.Minimum, p.Expires)
}

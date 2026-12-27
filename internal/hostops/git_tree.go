package hostops

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Generated artifacts need a baseline of their own. Include ignored files
// so the next deployment cannot silently discard edits or newly added data.
func buildDigest(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir+"/.git" && d.IsDir() {
			return filepath.SkipDir
		}
		if d.Name() == ".gitmodules" || d.Name() == ".git" || !d.IsDir() && !d.Type().IsRegular() {
			return denied
		}
		if d.IsDir() {
			return nil
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() {
			return denied
		}
		fmt.Fprintf(h, "%q %o %d\n", path[len(dir):], st.Mode().Perm()&0111, st.Size())
		n, e := io.Copy(h, f)
		if e != nil || n != st.Size() {
			return denied
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

// The build baseline excludes .git. A staged change can exist only in the
// index when someone has since restored the working copy.
func cleanBuild(live, prior string, git func(string, ...string) (string, error)) bool {
	if _, err := git(live, "diff", "--cached", "--quiet", "--no-ext-diff", "--no-textconv", "HEAD", "--"); err != nil {
		return false
	}
	digest, err := buildDigest(live)
	return err == nil && digest == prior
}

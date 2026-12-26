package hostops

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"syscall"
)

// Only the root worker selects log paths and journal match fields.
const siteLogDir = "/var/log/deploycp/system/sites"

var logToken = regexp.MustCompile("^[A-Z2-7]{26}$")

func (s *siteRecord) prepareLogs() error {
	if trustedParent(siteLogDir) != nil {
		return denied
	}
	if err := os.Mkdir(siteLogDir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(siteLogDir)
	if err != nil || rootDir(siteLogDir) != nil || info.Mode().Perm() != 0700 {
		return denied
	}
	s.LogID = rand.Text()
	for _, kind := range []string{"access", "error"} {
		if _, err := os.Lstat(s.logFile(kind)); !os.IsNotExist(err) {
			return denied
		}
	}
	return nil
}

func (s siteRecord) logFile(kind string) string {
	return fmt.Sprintf("%s/%s-%s-%s.log", siteLogDir, s.name(), s.LogID, kind)
}

func (r Request) siteLog(ctx context.Context) response {
	s, err := r.Log.load()
	if err != nil {
		return response{Failed: true}
	}
	if r.Operation == "site-vhost" {
		return response{Output: s.nginx()}
	}
	if r.Operation == "site-journal" || r.Operation == "site-unit" {
		if !s.ownsUnit(ctx) {
			return response{Failed: true}
		}
		if r.Operation == "site-unit" {
			return response{Output: s.Runtime.service(s.User)}
		}
		// A domain can be retired and re-created with the same unit name.
		// The site UID must also match the trusted journal metadata.
		cmd := command(ctx, "/usr/bin/journalctl", "--no-pager", "--quiet", "-n", strconv.Itoa(r.Lines), "_SYSTEMD_UNIT="+s.unit()+".service", "_UID="+strconv.Itoa(s.UID))
		var data limited
		cmd.Stdout = &data
		if cmd.Run() != nil {
			return response{Failed: true}
		}
		return response{Output: data.buf.String()}
	}
	kind := "access"
	if r.Operation == "site-error" {
		kind = "error"
	}
	path := s.logFile(kind)
	if !logToken.MatchString(s.LogID) || trustedParent(path) != nil {
		return response{Failed: true}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return response{Failed: true}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return response{Failed: true}
	}
	out, err := siteLogTail(f, st.Size(), r.Lines)
	return response{Failed: err != nil, Output: out}
}

func siteLogTail(f io.ReaderAt, size int64, lines int) (string, error) {
	start := max(int64(0), size-maxOutput)
	data, err := io.ReadAll(io.NewSectionReader(f, start, size-start))
	if err != nil {
		return "", err
	}
	end := len(bytes.TrimSuffix(data, []byte("\n")))
	for range lines {
		i := bytes.LastIndexByte(data[:end], '\n')
		if i < 0 {
			return string(data), nil
		}
		end = i
	}
	return string(data[end+1:]), nil
}

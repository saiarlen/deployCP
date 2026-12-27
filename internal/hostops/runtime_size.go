package hostops

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deploycp/internal/webpolicy"
	"golang.org/x/sys/unix"
)

const runtimeSizeLimit = 50000
const runtimeSizeTimeout = 5 * time.Second

type RuntimeSize struct {
	Directory string
	Bytes     uint64
	Capped    bool
}

// RuntimeDiskUsage sends only a site reference to the worker. A stale panel
// path must never display a different runtime directory's measurement.
func RuntimeDiskUsage(ctx context.Context, id uint, dir string, separated bool) (RuntimeSize, error) {
	ctx, cancel := context.WithTimeout(ctx, runtimeSizeTimeout)
	defer cancel()
	if !separated {
		return measureDirectory(ctx, dir, "", runtimeSizeLimit)
	}
	domain, _, _ := strings.Cut(strings.TrimPrefix(dir, sites), "/")
	ref := SiteRef{ID: id, Domain: domain}
	base := ref.Home() + "/htdocs"
	subdir := strings.TrimPrefix(dir, base+"/")
	if !ref.valid() || (dir != base && (!webpolicy.ValidPublicSubpath(subdir) || filepath.Join(base, subdir) != dir)) {
		return RuntimeSize{}, denied
	}
	data, err := Call(ctx, Request{Operation: "site-runtime-size", Log: &ref, Lines: 1}, nil)
	if err != nil {
		return RuntimeSize{}, err
	}
	var size RuntimeSize
	if json.Unmarshal([]byte(data), &size) != nil || size.Directory != dir {
		return RuntimeSize{}, denied
	}
	return size, nil
}

func (s siteRecord) runtimeSize(ctx context.Context) response {
	a := s.Runtime
	if a == nil || a.SiteRef != s.SiteRef || a.Kind != s.Kind || a.Port != s.Port || a.validate("site-runtime") != nil {
		return response{Failed: true}
	}
	ctx, cancel := context.WithTimeout(ctx, runtimeSizeTimeout)
	defer cancel()
	size, err := measureDirectory(ctx, s.Home(), filepath.Join("htdocs", a.WorkDir), runtimeSizeLimit)
	if err != nil {
		return response{Failed: true}
	}
	data, _ := json.Marshal(size)
	return response{Output: string(data)}
}

const dirFlags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_RDONLY | unix.O_CLOEXEC

// Pin each directory without following links, even during concurrent renames.
func openSiteDir(base, subdir string) (int, error) {
	fd, err := unix.Open(base, dirFlags, 0)
	if err != nil {
		return -1, err
	}
	for part := range strings.SplitSeq(subdir, "/") {
		if part == "" {
			continue
		}
		if part == ".." {
			unix.Close(fd)
			return -1, denied
		}
		next, err := unix.Openat(fd, part, dirFlags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func measureDirectory(ctx context.Context, base, subdir string, limit int) (RuntimeSize, error) {
	fd, err := openSiteDir(base, subdir)
	if err != nil {
		return RuntimeSize{}, err
	}
	size := RuntimeSize{Directory: filepath.Join(base, subdir)}
	var walk func(int, int) error
	walk = func(fd, depth int) error {
		dir := os.NewFile(uintptr(fd), "runtime")
		defer dir.Close()
		if depth > 128 {
			size.Capped = true
			return nil
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			names, err := dir.Readdirnames(128)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			for _, name := range names {
				if limit == 0 {
					size.Capped = true
					return nil
				}
				limit--
				var st unix.Stat_t
				if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return err
				}
				switch st.Mode & unix.S_IFMT {
				case unix.S_IFREG:
					if st.Size < 0 || uint64(st.Size) > ^uint64(0)-size.Bytes {
						return unix.EOVERFLOW
					}
					size.Bytes += uint64(st.Size)
				case unix.S_IFDIR:
					child, err := unix.Openat(fd, name, dirFlags, 0)
					if err != nil {
						return err
					}
					if err := walk(child, depth+1); err != nil || size.Capped {
						return err
					}
				}
			}
		}
	}
	err = walk(fd, 0)
	return size, err
}

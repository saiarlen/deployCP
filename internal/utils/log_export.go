package utils

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// LogWindow uses an inclusive start and exclusive end in Unix seconds.
// Zone is only used for log entries with no explicit offset.
type LogWindow struct {
	Since, Until int64
	Zone         string
}

func (p LogWindow) Valid() bool {
	return p.Since >= 0 && p.Since <= 253402300799 && (p.Until == 0 || p.Until > p.Since && p.Until <= 253402300800) && ValidZone(p.Zone)
}

var ErrLogDates = errors.New("No supported timestamps found. Choose All retained to download this log.")
var ErrLogChanged = errors.New("The log rotated during download. Try again.")
var ErrLogSize = errors.New("log export exceeds 256 MiB. Choose a shorter date range")

const MaxLogExport = 256 << 20

// Nginx access timestamps can come after the IP and request metadata.
// Application, panel and Nginx error timestamps normally start the line.
var accessDate = regexp.MustCompile(`\[(\d{2}/[A-Za-z]{3}/\d{4}:\d\d:\d\d:\d\d [+-]\d{4})\]`)

var structuredDate = regexp.MustCompile(`(?:^|,)[ \t]*"(?:time|timestamp|@timestamp|ts)"[ \t]*:[ \t]*"`)

func entryDate(line []byte, loc *time.Location) (time.Time, bool) {
	line = bytes.TrimLeft(line, " \t")
	if len(line) > 0 && line[0] == '{' {
		if pos := structuredDate.FindIndex(line[1:min(len(line), 1024)]); pos != nil {
			line = line[1+pos[1]:]
		}
	} else {
		line = bytes.TrimPrefix(line, []byte("time="))
	}
	if len(line) > 5 && line[0] == '[' && (line[5] == '-' || line[5] == '/') {
		line = line[1:]
	}
	if len(line) < 19 {
		return time.Time{}, false
	}
	if line[4] == '-' || line[4] == '/' {
		if line[10] == 'T' || line[10] == ' ' {
			stamp := string(line[:min(40, len(line))])
			end := 19
			if len(stamp) > end && (stamp[end] == '.' || stamp[end] == ',') {
				end++
				for end < len(stamp) && stamp[end] >= '0' && stamp[end] <= '9' {
					end++
				}
			}
			base := "2006-01-02" + stamp[10:11] + "15:04:05"
			if line[4] == '/' {
				base = "2006/01/02 15:04:05"
			}
			zone := strings.TrimLeft(stamp[end:], " \t")
			if strings.HasPrefix(zone, "Z") || strings.HasPrefix(zone, "UTC") || strings.HasPrefix(zone, "GMT") {
				t, err := time.Parse(base, stamp[:19])
				return t, err == nil
			}
			if len(zone) > 1 && (zone[0] == '+' || zone[0] == '-') && zone[1] >= '0' && zone[1] <= '9' {
				layout, n := "-0700", 5
				if len(zone) > 3 && zone[3] == ':' {
					layout, n = "-07:00", 6
				}
				if len(zone) < n {
					return time.Time{}, false
				}
				t, err := time.Parse(base+layout, stamp[:19]+zone[:n])
				return t, err == nil
			}
			t, err := time.ParseInLocation(base, stamp[:19], loc)
			return t, err == nil
		}
	}
	if m := accessDate.FindSubmatch(line[:min(512, len(line))]); m != nil {
		t, e := time.Parse("02/Jan/2006:15:04:05 -0700", string(m[1]))
		return t, e == nil
	}
	return time.Time{}, false
}

// Use fixed buffers even for long lines, retaining continuations of a dated entry.
func (p LogWindow) Copy(ctx context.Context, dst io.Writer, src io.Reader) error {
	loc, err := time.LoadLocation(p.Zone)
	if err != nil {
		return err
	}
	all := p.Since == 0 && p.Until == 0
	first, include, dated, anyLine := true, all, false, false
	r := bufio.NewReaderSize(src, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, e := r.ReadSlice('\n')
		if len(line) > 0 {
			anyLine = true
			if first && !all {
				if stamp, ok := entryDate(line, loc); ok {
					dated = true
					include = stamp.Unix() >= p.Since && (p.Until == 0 || stamp.Unix() < p.Until)
				}
			}
			if include {
				if _, err := dst.Write(line); err != nil {
					return err
				}
			}
		}
		first = e != bufio.ErrBufferFull
		if e == io.EOF {
			break
		}
		if e != nil && first {
			return e
		}
	}
	if anyLine && !all && !dated {
		return ErrLogDates
	}
	return nil
}

var rotation = regexp.MustCompile(`^(?:\.([1-9][0-9]{0,3})|-([0-9]{8}))(?:\.gz)?$`)

// Only include logrotate siblings of the exact, server-resolved filename.
// The directory is held open throughout discovery and reads.
func (p LogWindow) Files(ctx context.Context, dst io.Writer, path string, owner int) error {
	if !p.Valid() || !filepath.IsAbs(path) {
		return os.ErrInvalid
	}
	dir, base := filepath.Split(filepath.Clean(path))
	d, e := os.OpenFile(filepath.Clean(dir), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if e != nil {
		return e
	}
	defer d.Close()
	type part struct {
		name  string
		index int
		stat  unix.Stat_t
	}
	parts := []part{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := d.Readdirnames(512)
		for _, name := range names {
			if name == base {
				parts = append(parts, part{name: base, index: 100000001})
				continue
			}
			if !strings.HasPrefix(name, base) {
				continue
			}
			if m := rotation.FindStringSubmatch(name[len(base):]); m != nil {
				n, _ := strconv.Atoi(m[1] + m[2])
				if m[1] != "" {
					n = 100000000 - n
				}
				parts = append(parts, part{name: name, index: n})
			}
		}
		if len(parts) > 512 {
			return errors.New("too many log rotations")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if len(parts) == 0 {
		return os.ErrNotExist
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].index < parts[j].index })
	// Snapshot identities before reading. Holding the directory alone does
	// not protect a later rotation from being replaced during a long read.
	for i := range parts {
		file := &parts[i]
		if i > 0 && file.index == parts[i-1].index {
			return ErrLogChanged
		}
		if err := unix.Fstatat(int(d.Fd()), file.name, &file.stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
	}
	dated, undated := false, false
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		fd, err := unix.Openat(int(d.Fd()), part.name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), part.name)
		err = p.copyFile(ctx, dst, f, owner, &part.stat)
		f.Close()
		if errors.Is(err, ErrLogDates) {
			undated = true
		} else if err != nil {
			return err
		} else if part.stat.Size > 0 {
			dated = true
		}
	}
	if undated && !dated {
		return ErrLogDates
	}
	return nil
}

func (p LogWindow) copyFile(ctx context.Context, dst io.Writer, f *os.File, owner int, before *unix.Stat_t) error {
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink != 1 || owner >= 0 && int(st.Uid) != owner {
		return os.ErrPermission
	}
	if st.Dev != before.Dev || st.Ino != before.Ino || info.Size() < before.Size {
		return ErrLogChanged
	}
	var r io.Reader = io.NewSectionReader(f, 0, before.Size)
	if strings.HasSuffix(f.Name(), ".gz") {
		z, e := gzip.NewReader(r)
		if e != nil {
			return e
		}
		defer z.Close()
		r = z
	}
	err := p.Copy(ctx, dst, r)
	if next, e := f.Stat(); e != nil || next.Size() < before.Size {
		return ErrLogChanged
	}
	return err
}

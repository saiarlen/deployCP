package containers

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type LogQuery struct {
	All, Download, Deployment bool
	Since, Until              int64
	Release                   string
}

func (q LogQuery) valid() bool {
	return q.Since >= 0 && q.Since <= 253402300799 && (q.Until == 0 || q.Until > q.Since && q.Until <= 253402300800) && (q.Release == "" || revision.MatchString(q.Release))
}

var queryString = regexp.MustCompile("\\?[^\\s\"'<>]+")
var panNumber = regexp.MustCompile("(?i)\\b[a-z]{5}[0-9]{4}[a-z]\\b")
var sensitiveField = regexp.MustCompile(`(?i)(\b(?:[a-z0-9]+[_-])*(?:password|passwd|secret|token|authorization|api[_-]?key|pan)\b["']?\s*[:=]\s*)(?:"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|(?:bearer\s+|basic\s+)?[^\s,&}]+)`)
var logUserinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/"'<>]+@`)
var logCookie = regexp.MustCompile(`(?im)(\b(?:set-)?cookie:[ \t]*)[^\r\n]+`)
var singleDigit = regexp.MustCompile(`\b[0-9]\b`)

type logValues struct {
	values *strings.Replacer
	digits string
}

func maskFields(s string) string {
	s = logCookie.ReplaceAllString(s, "$1[hidden]")
	s = logUserinfo.ReplaceAllString(s, "${1}[hidden]@")
	s = queryString.ReplaceAllString(s, "?[hidden]")
	s = panNumber.ReplaceAllString(s, "[hidden]")
	return sensitiveField.ReplaceAllString(s, "$1[hidden]")
}

func maskLog(s string, vars *logValues) string {
	// Mask structured fields before short values can break their patterns.
	s = maskFields(s)
	if vars != nil {
		s = vars.values.Replace(s)
		// A flag such as DEBUG=1 still needs masking on its own. Do not
		// rewrite the version or HTTP status in "GET /api/v1/... 401".
		if vars.digits != "" {
			s = singleDigit.ReplaceAllStringFunc(s, func(v string) string {
				if strings.Contains(vars.digits, v) {
					return "[hidden]"
				}
				return v
			})
		}
	}
	return strings.ToValidUTF8(s, "?")
}

// Process complete lines before redacting. A split secret or a very long
// line must never leak into either the terminal or a downloaded archive.
type logWriter struct {
	pending  []byte
	skipping bool
	replace  *logValues
	label    string
	dst      io.Writer
}

func (w *logWriter) line() error {
	text := "[oversized log line omitted]"
	prefix := ""
	if !w.skipping {
		body := string(w.pending)
		if timestamp, rest, found := strings.Cut(body, " "); found && len(timestamp) <= 35 {
			if _, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
				prefix = timestamp + " "
				body = rest
			}
		}
		text = maskLog(body, w.replace)
	}
	if w.label != "" {
		prefix += "[" + w.label + "] "
	}
	text = prefix + text
	w.pending = w.pending[:0]
	w.skipping = false
	_, err := io.WriteString(w.dst, text+"\n")
	return err
}
func (w *logWriter) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 {
		part, rest, end := bytes.Cut(b, []byte{'\n'})
		if len(part)+len(w.pending) > 1<<20 {
			w.skipping = true
		}
		if !w.skipping {
			w.pending = append(w.pending, part...)
		}
		if end {
			if err := w.line(); err != nil {
				return 0, err
			}
		}
		b = rest
	}
	return n, nil
}

func (p *project) containerLogs(r Release, rows []Row, req Request, out io.Writer) (string, bool, error) {
	if !req.All && r.Plan.Services[req.Service] == nil {
		return "", false, invalid
	}
	if req.Download && out == nil {
		return "", false, invalid
	}
	replacer := logReplacer(r)
	var lines []string
	clipped, found := false, false
	for _, row := range rows {
		if row.ID == "" || !req.All && req.Service != row.Name {
			continue
		}
		if r.Plan.Services[row.Name] == nil || !containerID.MatchString(row.ID) {
			return "", false, invalid
		}
		found = true
		args := []string{"logs", "--timestamps"}
		// Docker tails the current container before applying --until. An older
		// date range can disappear entirely. Keep the bounded tail here instead.
		if !req.Download && (req.Until == 0 || req.Until > time.Now().Unix()) {
			args = append(args, "--tail", strconv.Itoa(req.Lines))
		}
		if req.Since != 0 {
			args = append(args, "--since", strconv.FormatInt(req.Since, 10))
		}
		if req.Until != 0 {
			args = append(args, "--until", strconv.FormatInt(req.Until, 10))
		}
		var preview tail
		w := &logWriter{replace: replacer, dst: &preview}
		if req.Download {
			w.dst = out
		}
		if req.All {
			w.label = row.Name
		}
		if p.run(nil, w, append(args, row.ID)...) != nil {
			return "", false, errors.New("container logs unavailable. Check the service or choose a shorter time range")
		}
		if len(w.pending) > 0 || w.skipping {
			if err := w.line(); err != nil {
				return "", false, err
			}
		}
		if req.Download || len(preview.b) == 0 {
			continue
		}
		if preview.clipped {
			clipped = true
			_, preview.b, _ = bytes.Cut(preview.b, []byte{'\n'})
			if len(preview.b) == 0 {
				continue
			}
		}
		lines = append(lines, strings.Split(strings.TrimSuffix(string(preview.b), "\n"), "\n")...)
	}
	if !found {
		return "", false, errors.New("no retained container for the selected log source")
	}
	if req.All {
		slices.SortStableFunc(lines, func(a, b string) int {
			left, _, _ := strings.Cut(a, " ")
			right, _, _ := strings.Cut(b, " ")
			return strings.Compare(left, right)
		})
	}
	if len(lines) > req.Lines {
		lines = lines[len(lines)-req.Lines:]
		clipped = true
	}
	s := strings.Join(lines, "\n")
	if len(s) > 32768 {
		clipped = true
		_, s, _ = strings.Cut(s[len(s)-32768:], "\n")
	}
	if clipped && s == "" {
		s = "[oversized line omitted from preview. Download the range to view retained output.]"
	}
	return s, clipped, nil
}

// Only the current operation's redacted build tail is visible while the
// worker has the exclusive deployment lock.
type buildOutput struct {
	tail
	project *project
	release Release
	last    time.Time
	live    bool
}

func (w *buildOutput) Write(b []byte) (int, error) {
	n, _ := w.tail.Write(b)
	if w.live && time.Since(w.last) > time.Second {
		if i := bytes.LastIndexByte(w.b, '\n'); i >= 0 {
			data := w.b[:i]
			if w.clipped {
				_, data, _ = bytes.Cut(data, []byte{'\n'})
			}
			_ = atomic(w.project.root+"/progress.log", []byte(redact(w.release, string(data))))
			w.last = time.Now()
		}
	}
	return n, nil
}

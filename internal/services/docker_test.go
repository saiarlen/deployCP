package services

import (
	"bytes"
	"deploycp/internal/containers"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func TestContainerAlerts(t *testing.T) {
	var w dockerWatch
	s := containers.Summary{Active: "1", Status: "Unhealthy", Options: containers.Options{Failures: 2, Successes: 2, Grace: 20}, Rows: []containers.Row{{State: "running", Memory: "1.5GiB / 2GiB", CPU: "12.3%"}, {State: "running", Memory: "32MiB / 128MiB", CPU: "2%"}}}
	now := time.Now()
	m := metric(1, s, now)
	if m.Memory != 1568 || m.CPU != 14.3 || m.Running != 2 || !m.Available {
		t.Fatal(m)
	}
	for i, status := range []string{"Unhealthy", "Unhealthy", "Unhealthy", "Healthy", "Healthy", "Stopped"} {
		s.Status = status
		a, r := w.observe(s, now.Add(time.Duration(i)*time.Minute))
		if a != (i == 2) || r != (i >= 4) {
			t.Fatal(i, a, r)
		}
	}
}

func TestDatabaseTransfer(t *testing.T) {
	script := bytes.Repeat([]byte("SELECT 1;\n"), 300000)
	req := containers.Request{Action: "database"}
	for _, mode := range []string{"query", "import", "export", "tables"} {
		req.DB.Mode = mode
		var result bytes.Buffer
		_, err := databaseTransfer(req, script, &result, func(fd *os.File) (string, error) {
			if mode == "tables" {
				if fd != nil {
					t.Fatal("unexpected stream")
				}
				return "", nil
			}
			if mode == "export" {
				_, e := fd.Write(script)
				return "", e
			}
			_, e := io.Copy(&result, fd)
			return "", e
		})
		if err != nil || mode != "tables" && !bytes.Equal(result.Bytes(), script) {
			t.Fatalf("%s transfer failed: %v", mode, err)
		}
	}
	req.DB.Mode = "export"
	if _, e := databaseTransfer(req, nil, io.Discard, func(*os.File) (string, error) { return "", nil }); e == nil {
		t.Fatal("empty export")
	}
	req.DB.Mode = "query"
	rejected := errors.New("denied")
	if _, e := databaseTransfer(req, script, nil, func(*os.File) (string, error) { return "", rejected }); !errors.Is(e, rejected) {
		t.Fatal(e)
	}
}

func TestLogTransfer(t *testing.T) {
	req := containers.Request{ID: 1, Action: "logs", Lines: 100, LogQuery: containers.LogQuery{Download: true, All: true}}
	for _, size := range []int{0, 65536, 4 << 20} {
		var out bytes.Buffer
		data := bytes.Repeat([]byte("x"), size)
		_, err := databaseTransfer(req, nil, &out, func(w *os.File) (string, error) { _, err := w.Write(data); return "", err })
		if err != nil || !bytes.Equal(data, out.Bytes()) {
			t.Fatal("log transfer failed", size, err)
		}
	}
	if _, err := databaseTransfer(req, nil, nil, func(*os.File) (string, error) { t.Fatal("missing export destination"); return "", nil }); err == nil {
		t.Fatal("accepted missing destination")
	}
}

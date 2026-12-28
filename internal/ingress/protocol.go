package ingress

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// One request per connection. Only the worker parses public HTTP framing.
// The supervisor takes no user ID, roles, shell commands or paths for host
// operations from this protocol. Normal panel middleware runs on every request.
const (
	MaxMetadata = 64 << 10
	MaxBody     = 4 << 20 // Fiber's default
)

type Request struct {
	Method, Target, Host string
	Peer                 netip.AddrPort
	Headers              http.Header
	Size                 int
}

func HopHeader(key string) bool {
	switch strings.ToLower(key) {
	case "connection", "proxy-connection", "transfer-encoding", "upgrade", "trailer", "te", "keep-alive", "proxy-authenticate", "proxy-authorization":
		return true
	}
	return false
}

func valid(s string) bool {
	return !strings.ContainsAny(s, "\x00\r\n")
}

func (q Request) Allowed() bool {
	switch q.Method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH":
	default:
		return false
	}
	if !q.Peer.IsValid() || q.Size < 0 || q.Size > MaxBody || !strings.HasPrefix(q.Target, "/") || !valid(q.Host) || q.Host == "" {
		return false
	}
	if _, err := url.ParseRequestURI(q.Target); err != nil {
		return false
	}
	for k, values := range q.Headers {
		if k == "" || !valid(k) || strings.ContainsAny(k, ": \t") {
			return false
		}
		for _, v := range values {
			if !valid(v) {
				return false
			}
		}
	}
	return true
}

func Proxy(dial func() (net.Conn, error)) http.Handler {
	slots := make(chan struct{}, 32)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.ContentLength > MaxBody {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		q := Request{Method: r.Method, Target: r.RequestURI, Host: r.Host, Peer: peer, Headers: r.Header, Size: len(body)}
		if !q.Allowed() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		meta, err := json.Marshal(q)
		if err != nil || len(meta) > MaxMetadata {
			w.WriteHeader(http.StatusRequestHeaderFieldsTooLarge)
			return
		}
		c, err := dial()
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer c.Close()
		if binary.Write(c, binary.BigEndian, uint32(len(meta))) != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if _, err = c.Write(meta); err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if len(body) > 0 {
			if _, err = c.Write(body); err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
		}
		resp, err := http.ReadResponse(bufio.NewReader(c), r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, values := range resp.Header {
			if !HopHeader(k) {
				w.Header()[k] = values
			}
		}
		w.WriteHeader(resp.StatusCode)
		if resp.Header.Get("Content-Type") == "text/event-stream" {
			// Release this one-request connection when the tab closes, even
			// while waiting for the next event. Closing the body first would
			// drain the rest of the stream.
			stop := context.AfterFunc(r.Context(), func() { _ = c.Close() })
			defer stop()
			defer c.Close()
			buf := make([]byte, 4096)
			for {
				n, e := resp.Body.Read(buf)
				if n > 0 {
					if _, err = w.Write(buf[:n]); err != nil {
						return
					}
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
				}
				if e != nil {
					return
				}
			}
		}
		if _, err = io.Copy(w, resp.Body); err != nil {
			panic(http.ErrAbortHandler)
		}
	})
}

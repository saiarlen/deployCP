package panellistener

import (
	"bufio"
	"bytes"
	"deploycp/internal/ingress"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

func roundTrip(handler fasthttp.RequestHandler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	ingress.Proxy(func() (net.Conn, error) {
		client, server := net.Pipe()
		go func() { defer server.Close(); handle(server, handler) }()
		return client, nil
	}).ServeHTTP(w, r)
	return w
}

func TestRoundTrip(t *testing.T) {
	app := fiber.New(fiber.Config{EnableTrustedProxyCheck: true, TrustedProxies: []string{"127.0.0.1"}, ProxyHeader: "X-Real-IP"})
	app.Post("/test", func(c *fiber.Ctx) error {
		f, err := c.FormFile("upload")
		if err != nil {
			return err
		}
		c.Cookie(&fiber.Cookie{Name: "a", Value: "one", HTTPOnly: true})
		c.Cookie(&fiber.Cookie{Name: "b", Value: "two"})
		return c.Status(201).SendString(strings.Join([]string{c.IP(), c.Hostname(), c.Cookies("session"), c.Query("q"), c.FormValue("csrf"), f.Filename}, "|"))
	})
	h := app.Handler()
	for peer, want := range map[string]string{"127.0.0.1:4444": "192.0.2.3", "198.51.100.7:5555": "198.51.100.7"} {
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		form.WriteField("csrf", "token")
		part, _ := form.CreateFormFile("upload", "one.png")
		part.Write([]byte("fixture"))
		form.Close()
		r := httptest.NewRequest("POST", "/test?q=a%2Bb", &b)
		r.RemoteAddr = peer
		r.Host = "panel.test"
		r.AddCookie(&http.Cookie{Name: "session", Value: "existing"})
		r.Header.Set("X-Real-IP", "192.0.2.3")
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := roundTrip(h, r)
		if w.Code != 201 || len(w.Result().Cookies()) != 2 || w.Body.String() != want+"|panel.test|existing|a+b|token|one.png" {
			t.Fatalf("%d %v %q", w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestStreamAndHead(t *testing.T) {
	data := strings.Repeat("x", 128<<10)
	for _, method := range []string{"GET", "HEAD"} {
		r := httptest.NewRequest(method, "/asset", nil)
		w := roundTrip(func(c *fasthttp.RequestCtx) { c.SetBodyStream(strings.NewReader(data), len(data)) }, r)
		if w.Code != 200 || w.Header().Get("Content-Length") != "131072" || (method == "GET" && w.Body.String() != data) || (method == "HEAD" && w.Body.Len() != 0) {
			t.Fatalf("%s: %d %v %d", method, w.Code, w.Header(), w.Body.Len())
		}
	}
}

func TestRequestLimits(t *testing.T) {
	for _, r := range []*http.Request{
		httptest.NewRequest("CONNECT", "localhost:1234", nil),
		httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", ingress.MaxBody+1))),
		httptest.NewRequest("GET", "/"+strings.Repeat("x", ingress.MaxMetadata), nil),
	} {
		w := httptest.NewRecorder()
		ingress.Proxy(func() (net.Conn, error) { t.Fatal("invalid request reached supervisor"); return nil, nil }).ServeHTTP(w, r)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatal(w.Code)
		}
	}
}

func TestSupervisorRejectsInvalidFrames(t *testing.T) {
	good := ingress.Request{Method: "GET", Target: "/", Host: "panel.test", Peer: netip.MustParseAddrPort("192.0.2.1:80")}
	for _, modify := range []func(*ingress.Request){
		func(q *ingress.Request) { q.Method = "EXEC" },
		func(q *ingress.Request) { q.Target = "http://localhost" },
		func(q *ingress.Request) { q.Host = "host\r\nbad" },
		func(q *ingress.Request) { q.Size = -1 },
		func(q *ingress.Request) { q.Size = ingress.MaxBody + 1 },
		func(q *ingress.Request) { q.Size = 3 }, // truncated body
		func(q *ingress.Request) { q.Headers = http.Header{"Cookie": {"bad\nheader"}} },
		func(q *ingress.Request) { q.Peer = netip.AddrPort{} },
	} {
		q := good
		modify(&q)
		data, _ := json.Marshal(q)
		client, server := net.Pipe()
		go func() {
			defer client.Close()
			binary.Write(client, binary.BigEndian, uint32(len(data)))
			client.Write(data)
		}()
		handle(server, func(*fasthttp.RequestCtx) { t.Error("invalid request accepted") })
		server.Close()
	}
}

// The first small event must reach the browser before the writer closes.
func TestEventStreamIncrementalDelivery(t *testing.T) {
	release := make(chan struct{})
	proxy := ingress.Proxy(func() (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			handle(server, func(ctx *fasthttp.RequestCtx) {
				ctx.SetContentType("text/event-stream")
				ctx.SetBodyStreamWriter(func(w *bufio.Writer) {
					_, _ = w.WriteString("data: {}\n\n")
					_ = w.Flush()
					<-release
				})
			})
		}()
		return client, nil
	})
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer close(release)
	client := server.Client()
	client.Timeout = 3 * time.Second
	resp, err := client.Get(server.URL + "/dashboard/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: {}\n" {
		t.Fatalf("%q: %v", line, err)
	}
	// A closed tab must release its proxy slot even when the controller
	// hasn't sent another sample or finished the stream.
	resp.Body.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("proxy continued waiting for events after disconnect")
	}
}

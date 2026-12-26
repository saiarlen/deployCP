package panellistener

import (
	"bufio"
	"deploycp/internal/ingress"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"

	"strings"
	"time"

	"github.com/valyala/fasthttp"
)

func handle(c net.Conn, handler fasthttp.RequestHandler) {
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var n uint32
	if binary.Read(c, binary.BigEndian, &n) != nil || n == 0 || n > ingress.MaxMetadata {
		return
	}
	meta := make([]byte, n)
	if _, err := io.ReadFull(c, meta); err != nil {
		return
	}
	var q ingress.Request
	if json.Unmarshal(meta, &q) != nil || !q.Allowed() {
		return
	}
	body := make([]byte, q.Size)
	if _, err := io.ReadFull(c, body); err != nil {
		return
	}

	var ctx fasthttp.RequestCtx
	ctx.Init(&fasthttp.Request{}, net.TCPAddrFromAddrPort(q.Peer), nil)
	defer ctx.Request.Reset()
	defer ctx.Response.Reset()
	defer ctx.ResetUserValues()
	h := &ctx.Request.Header
	h.SetMethod(q.Method)
	ctx.Request.SetRequestURI(q.Target)
	h.SetHost(q.Host)
	for k, values := range q.Headers {
		switch strings.ToLower(k) {
		case "host", "content-length", "expect":
			continue
		}
		if ingress.HopHeader(k) {
			continue
		}
		for _, v := range values {
			h.Add(k, v)
		}
	}
	ctx.Request.SetBodyRaw(body)
	h.SetContentLength(q.Size)
	handler(&ctx)
	ctx.Response.SkipBody = q.Method == "HEAD"
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Minute))
	out := bufio.NewWriter(c)
	if ctx.Response.Write(out) == nil {
		_ = out.Flush()
	}
}

package handlers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

// ServeSiteFiles runs after dropping privileges inside the one-site sandbox.
// It never loads configuration, session keys, SQLite or the ordinary router.
func ServeSiteFiles() error {
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		return errors.New("file worker requires a site identity")
	}
	conn, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	defer conn.Close()
	app := fiber.New(fiber.Config{BodyLimit: 128 << 20, DisableStartupMessage: true})
	h := &ElfinderHandler{}
	app.All("/websites/:id/elfinder", func(c *fiber.Ctx) error { return h.fileCommand(c, &models.Website{}, "/site") })
	srv := fasthttp.Server{Handler: app.Handler(), DisableKeepalive: true, MaxRequestBodySize: 128 << 20, ReadTimeout: time.Minute, WriteTimeout: 5 * time.Minute}
	return srv.ServeConn(conn)
}

func proxySiteFiles(c *fiber.Ctx, site *models.Website, root string) error {
	if site.SiteUser == nil || !site.SiteUser.IsActive || root != site.SiteUser.HomeDirectory {
		return fiber.ErrForbidden
	}
	if c.Method() == fiber.MethodGet {
		switch c.Query("cmd") {
		case "open", "tree", "parents", "ls", "get", "search", "size", "file":
		default:
			return fiber.ErrMethodNotAllowed
		}
		if len(c.Body()) != 0 {
			return fiber.ErrBadRequest
		}
	}
	files := &hostops.SiteArchive{User: site.SiteUser.Username, Home: root}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	// Pin the route and forward only its query and content type. Panel cookies,
	// authorization headers, and the controller connection are never passed.
	target := "http://worker/websites/" + strconv.FormatUint(uint64(site.ID), 10) + "/elfinder"
	req, err := http.NewRequestWithContext(ctx, c.Method(), target, bytes.NewReader(c.Body()))
	if err != nil {
		cancel()
		return err
	}
	req.URL.RawQuery = string(c.Context().QueryArgs().QueryString())
	req.Header.Set("Content-Type", c.Get("Content-Type"))
	req.Close = true
	transport := http.Transport{DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: time.Minute}
	transport.DialContext = func(_ context.Context, _, _ string) (net.Conn, error) {
		pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			return nil, err
		}
		syscall.CloseOnExec(pair[0])
		syscall.CloseOnExec(pair[1])
		local := os.NewFile(uintptr(pair[0]), "controller")
		worker := os.NewFile(uintptr(pair[1]), "file-worker")
		conn, err := net.FileConn(local)
		local.Close()
		if err != nil {
			worker.Close()
			return nil, err
		}
		go func() {
			defer worker.Close()
			_, _ = hostops.Call(ctx, hostops.Request{Operation: "site-files", Archive: files}, worker)
		}()
		return conn, nil
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		cancel()
		return fiber.NewError(502, "isolated file worker unavailable")
	}
	for _, name := range []string{"Content-Type", "Content-Disposition"} {
		if value := resp.Header.Get(name); value != "" {
			c.Set(name, value)
		}
	}
	c.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Status(resp.StatusCode)
	return c.SendStream(&siteResponse{ReadCloser: resp.Body, cancel: cancel}, int(resp.ContentLength))
}

type siteResponse struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r *siteResponse) Close() error { defer r.cancel(); return r.ReadCloser.Close() }

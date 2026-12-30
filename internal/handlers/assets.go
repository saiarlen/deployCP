package handlers

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

// Releases replace the frontend and restart the panel. Include standalone CSS
// and page scripts so a CSS-only update also changes the shared URL version.
var AssetVersion = sync.OnceValue(func() string {
	h := sha256.New()
	for _, pattern := range []string{"*.js", "css/*.css", "vendor/auth*.js", "vendor/panel.js", "vendor/lucide.min.js", "vendor/*.css"} {
		files, _ := filepath.Glob("frontend/assets/" + pattern)
		for _, file := range files {
			if content, err := os.ReadFile(file); err == nil {
				fmt.Fprintf(h, "%s:%d:", file, len(content))
				h.Write(content)
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:12])
})

// Only preload the current page and its shared shell. A missing or ambiguous
// build still works through Vite's imports.
var panelModules = sync.OnceValue(func() map[string][]string {
	modules := map[string][]string{}
	for page, chunk := range map[string]string{
		"dashboard_index": "Dashboard", "platforms_index": "Platforms", "platforms_new": "versions",
		"platforms_show": "Management", "docker_index": "DockerWorkspace", "docker_database": "DockerDatabase",
		"settings_index": "Settings", "profile_index": "Profile", "updates_index": "Updates", "": "",
	} {
		for _, name := range []string{"client", "workspace", chunk} {
			if name == "" {
				continue
			}
			files, _ := filepath.Glob("frontend/assets/vendor/" + name + "-????????.js")
			if len(files) == 1 {
				modules[page] = append(modules[page], filepath.Base(files[0]))
			}
		}
	}
	return modules
})

var hashedAsset = regexp.MustCompile(`^/assets/vendor/[\w.-]+-[\w-]{8}\.(js|woff2)$`)

// Fiber's generic matcher accepts prefix matches and can let a wildcard
// override an explicit gzip;q=0. Only send a representation the client accepts.
func acceptsGzip(header string) bool {
	gzip, identity, wildcard := -1.0, -1.0, -1.0
	for item := range strings.SplitSeq(header, ",") {
		name, params, weighted := strings.Cut(item, ";")
		q := 1.0
		if weighted {
			k, v, _ := strings.Cut(params, "=")
			weight, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if !strings.EqualFold(strings.TrimSpace(k), "q") || err != nil || !(weight >= 0 && weight <= 1) {
				weight = 0
			}
			q = weight
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "gzip":
			gzip = q
		case "identity":
			identity = q
		case "*":
			wildcard = q
		}
	}
	if gzip < 0 {
		gzip = wildcard
	}
	return gzip > 0 && gzip >= identity
}

// Fiber calls this only for files served by the static handler.
func CachePanelAsset(c *fiber.Ctx) error {
	path := c.Path()
	text := strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") || strings.HasSuffix(path, ".svg")
	if text {
		c.Vary("Accept-Encoding")
	}
	if c.Response().StatusCode() != fiber.StatusOK {
		return nil
	}
	versioned := (strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css")) && c.Query("v") == AssetVersion()
	if versioned || hashedAsset.MatchString(path) {
		c.Response().Header.Del("Pragma")
		c.Response().Header.Del("Expires")
		c.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	// The release tree is read-only. Cache the compressed representation
	// per static file, never per query string or for dynamic responses.
	if text && c.Method() == "GET" && acceptsGzip(c.Get("Accept-Encoding")) && c.GetRespHeader("Content-Encoding") == "" {
		key := string(c.Context().Path())
		body, ok := compressedAssets.Load(key)
		if !ok {
			raw := c.Response().Body()
			if len(raw) == 0 {
				return nil
			}
			body, _ = compressedAssets.LoadOrStore(key, fasthttp.AppendGzipBytes(nil, raw))
		}
		data := body.([]byte)
		c.Response().SetBodyRaw(data)
		c.Response().Header.SetContentLength(len(data))
		c.Set("Content-Encoding", "gzip")
	}
	return nil
}

var compressedAssets sync.Map

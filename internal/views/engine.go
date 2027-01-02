package views

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	jet "github.com/gofiber/template/jet/v2"

	"deploycp/internal/branding"
	"deploycp/internal/config"
	"deploycp/internal/utils"
)

func NewEngine(_ *config.Config, brand ...func() branding.Choice) *jet.Engine {
	// Fiber loads the full set at startup. Reloading inside Render can expose
	// a partially loaded set to another request. Air watches template edits.
	engine := jet.New(resolveTemplateDir(), ".jet.html")
	engine.AddFunc("databaseAddress", func(host string, port int) string {
		host = strings.TrimSpace(host)
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
		return net.JoinHostPort(host, strconv.Itoa(port))
	})
	engine.AddFunc("panelZone", func() string { return utils.PanelLocation().String() })
	engine.AddFunc("panelNow", func() string { return time.Now().In(utils.PanelLocation()).Format("15:04 MST (UTC-07:00)") })
	engine.AddFunc("cronNext", func(spec string) string { return nextCron(spec, serverClock()) })
	engine.AddFunc("serverZone", func() string {
		now := serverClock()
		return now.Location().String() + " · " + now.Format("15:04 MST (UTC-07:00)")
	})
	engine.AddFunc("backupSize", func(size int64) string {
		if size < 1024 {
			return fmt.Sprintf("%d B", size)
		}
		n := float64(size)
		for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
			n /= 1024
			if n < 1024 {
				return fmt.Sprintf("%.1f %s", n, unit)
			}
		}
		return fmt.Sprintf("%d B", size)
	})
	engine.AddFunc("panelDate", func(t *time.Time, iso bool) string {
		if t == nil {
			return ""
		}
		layout := "Jan 2, 2006"
		if iso {
			layout = "2006-01-02"
		}
		return t.In(utils.PanelLocation()).Format(layout)
	})
	engine.AddFunc("formatTime", func(t time.Time) string {
		return t.In(utils.PanelLocation()).Format("2006-01-02 15:04:05")
	})
	engine.AddFunc("formatTimePtr", func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(utils.PanelLocation()).Format("2006-01-02 15:04:05")
	})
	engine.AddFunc("healthLabel", func(state string) string {
		if state == "" {
			return "Unknown"
		}
		label := strings.ReplaceAll(state, "_", " ")
		return strings.ToUpper(label[:1]) + label[1:]
	})
	engine.AddFunc("formatPct", func(v float64) string {
		return fmt.Sprintf("%.1f%%", v)
	})
	engine.AddFunc("formatFloat1", func(v float64) string {
		return fmt.Sprintf("%.1f", v)
	})
	engine.AddFunc("panelFavicon", branding.FaviconURL)
	engine.AddFunc("accentColor", branding.AccentColor)
	engine.AddFunc("accentVars", func(value any) string {
		color, _ := value.(string)
		if shades := branding.CustomAccent(color); shades != nil {
			return "--custom-light:" + shades.Light + ";--custom-dark:" + shades.Dark
		}
		return ""
	})
	engine.AddFunc("brandIcons", brandIcons)
	currentBrand := func() branding.Choice { return branding.Choice{Logo: "bolt"} }
	if len(brand) > 0 {
		currentBrand = brand[0]
	}
	engine.AddFunc("panelBrand", currentBrand)
	engine.AddFunc("platformShowURL", func(kind string, id any) string {
		v, ok := anyToUint(id)
		if !ok {
			return "/platforms"
		}
		return utils.PlatformShowURL(kind, v)
	})
	engine.AddFunc("sameDomain", strings.EqualFold)
	engine.AddFunc("authUserLabel", authUserLabel)
	return engine
}

func anyToUint(v any) (uint, bool) {
	switch t := v.(type) {
	case uint:
		return t, t > 0
	case uint8:
		return uint(t), t > 0
	case uint16:
		return uint(t), t > 0
	case uint32:
		return uint(t), t > 0
	case uint64:
		return uint(t), t > 0
	case int:
		if t <= 0 {
			return 0, false
		}
		return uint(t), true
	case int8:
		if t <= 0 {
			return 0, false
		}
		return uint(t), true
	case int16:
		if t <= 0 {
			return 0, false
		}
		return uint(t), true
	case int32:
		if t <= 0 {
			return 0, false
		}
		return uint(t), true
	case int64:
		if t <= 0 {
			return 0, false
		}
		return uint(t), true
	case string:
		n, err := strconv.ParseUint(t, 10, 64)
		if err != nil || n == 0 {
			return 0, false
		}
		return uint(n), true
	}

	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return 0, false
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0, false
		}
		return anyToUint(rv.Elem().Interface())
	}
	return 0, false
}

func authUserLabel(v any) string {
	fields := []string{"Username", "Name", "Email"}
	for _, field := range fields {
		if value := stringField(v, field); value != "" {
			lower := strings.ToLower(strings.TrimSpace(value))
			if lower != "null" && lower != "<nil>" {
				return value
			}
		}
	}
	return "Account"
}

func stringField(v any, field string) string {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return ""
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return ""
	}
	fv := rv.FieldByName(field)
	if !fv.IsValid() || fv.Kind() != reflect.String {
		return ""
	}
	return strings.TrimSpace(fv.String())
}

func resolveTemplateDir() string {
	candidates := []string{
		"./frontend/templates",
		"../frontend/templates",
		"../../frontend/templates",
		"../../../frontend/templates",
		"./templates",
		"../templates",
		"../../templates",
		"../../../templates",
	}
	for _, c := range candidates {
		if stat, err := os.Stat(filepath.Clean(c)); err == nil && stat.IsDir() {
			return filepath.Clean(c)
		}
	}
	return "./templates"
}

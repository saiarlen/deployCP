package views

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/services"
)

func TestTemplatesLoad(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatalf("load templates: %v", err)
	}
}

func TestConcurrentLayoutRendering(t *testing.T) {
	engine := NewEngine(&config.Config{})
	engine.Directory = t.TempDir()
	for name, body := range map[string]string{"layout": "<main>{{ embed() }}</main>", "page": "{{ Title }}"} {
		if err := os.WriteFile(filepath.Join(engine.Directory, name+".jet.html"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			var out bytes.Buffer
			title := fmt.Sprintf("request-%d", i)
			if err := engine.Render(&out, "page", map[string]any{"Title": title}, "layout"); err != nil {
				t.Error(err)
			} else if out.String() != "<main>"+title+"</main>" {
				t.Errorf("wrong layout for %s: %q", title, out.String())
			}
		})
	}
	wg.Wait()
}

func TestPlatformsIndexRendersPerDomainSchemes(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	platforms := []services.DashboardPlatform{{Name: "example", Link: "/platforms/example", Domains: []services.PlatformDomain{
		{Name: "secure.example.com", Primary: true, URL: "https://secure.example.com/"},
		{Name: "plain.example.com", URL: "http://plain.example.com/"},
	}}}
	var rendered bytes.Buffer
	if err := engine.Render(&rendered, "platforms_index", map[string]any{
		"Items": platforms, "PlatformJSON": "[]", "CanCreate": false,
	}); err != nil {
		t.Fatal(err)
	}
	content := rendered.String()
	for _, want := range []string{
		`href="https://secure.example.com/"`,
		`href="http://plain.example.com/"`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("rendered platform links missing %q", want)
		}
	}
}

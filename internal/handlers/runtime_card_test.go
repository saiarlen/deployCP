package handlers

import (
	"testing"

	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestSystemRuntimeIsNotAnIndependentCopy(t *testing.T) {
	for _, kind := range []string{"node", "go", "python"} {
		v := kind + "22.4.1"
		def := services.RuntimeDefaultStatus{Runtime: kind, Version: v, Binary: "/usr/bin/" + kind}
		if currentRuntime(kind, v, def) {
			t.Fatal("blocked an independent copy", kind)
		}
		def.Managed = true
		if !currentRuntime(kind, v, def) {
			t.Fatal("missed a managed default", kind)
		}
	}
	if !currentRuntime("php", "8.5", services.RuntimeDefaultStatus{Runtime: "php", Version: "8.5.4"}) {
		t.Fatal("missing PHP series alias")
	}
}

func TestPinnedWebsiteRuntimeUsage(t *testing.T) {
	site := models.Website{Type: "python", ShellRuntime: "python", ShellRuntimeVersion: "python3.14"}
	if !siteUsesVersion(site, "python", "python3.14") || siteUsesVersion(site, "python", "python3.13") || siteUsesVersion(site, "node", "python3.14") {
		t.Fatal("incorrect shell usage for a site without a service")
	}
	php := models.Website{Type: "php", PHPVersion: "8.5.4"}
	if !siteUsesVersion(php, "php", "8.5") || siteUsesVersion(php, "php", "8.4") {
		t.Fatal("incorrect FPM usage")
	}
}

func TestSSHCommandPortSelection(t *testing.T) {
	for ports, want := range map[string]string{"22": "ssh", "7722": "ssh -p 7722", "7722,22": "ssh", "7722,8022": "ssh -p 7722", "": "", "0": "", "65536": "", "22,invalid": "", "22 -v": "", "0077": ""} {
		if got := sshPrefixForPorts(ports); got != want {
			t.Errorf("ports %q got %q, want %q", ports, got, want)
		}
	}
}

func TestSiteSSHCommand(t *testing.T) {
	for _, addr := range []string{"dev.test", "192.0.2.14", "2001:db8::2"} {
		if siteSSHCommand("ssh -p 7722", "sample", addr) != "ssh -p 7722 sample@"+addr {
			t.Fatal(addr)
		}
	}
	if siteSSHCommand("", "sample", "dev.test") != "" || siteSSHCommand("ssh", "sample", "host;other") != "" || siteSSHCommand("ssh", "-o", "dev.test") != "" {
		t.Fatal("unsafe SSH command")
	}
}

func TestRuntimeDirectorySegment(t *testing.T) {
	for path, want := range map[string]string{
		"/home/deploycp-sites/htdocs.test/htdocs":                "",
		"/home/deploycp-sites/htdocs-app.test/htdocs/server/api": "server/api",
		"/home/deploycp-sites/demo.test/htdocs/src/htdocs":       "src/htdocs",
		"/home/htdocs-other":                                     ""} {
		if got := rootPathSuffix(path); got != want {
			t.Errorf("%q suffix %q, want %q", path, got, want)
		}
	}
}

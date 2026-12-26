package services

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"deploycp/internal/hostops"
)

type RuntimeCatalog struct {
	Entries     []RuntimeVersionState
	Choices     []string
	Source      string
	Unavailable bool
	Builds      map[string]bool
	Portable    map[string]bool
	Updated     string
	MissingFPM  bool
}

// Read the local package indexes once for the runtime cards. Never run a
// plugin installer or write to the runtime root from a separated controller.
func (s *SettingsService) RuntimeCatalogs(kinds ...string) map[string]RuntimeCatalog {
	dry := strings.EqualFold(strings.TrimSpace(s.cfg.Features.PlatformMode), "dryrun")
	manager := s.detectPackageManager()
	var apt map[string][]string
	var rpm map[string][]string
	needIndex := !dry && (!s.cfg.App.Separated || slices.Contains(kinds, "python") || slices.Contains(kinds, "php"))
	if needIndex && manager == "apt" {
		apt = aptRuntimeCandidates()
	} else if needIndex && s.cfg.App.Separated && manager == "dnf" {
		rpm, _ = hostops.RPMVersions(context.Background())
	}
	result := make(map[string]RuntimeCatalog)
	for _, kind := range kinds {
		if runtimeVersionKey(kind) == "" {
			continue
		}
		c := RuntimeCatalog{Entries: s.RuntimeVersionStates(kind)}
		installed := map[string]struct{}{}
		for _, entry := range c.Entries {
			if entry.Verified || !entry.Manageable {
				installed[entry.Version] = struct{}{}
			}
		}
		if dry {
			c.Source = "Configured versions"
			c.Choices = s.configuredRuntimeVersions(kind)
		} else if s.cfg.App.Separated && (kind == "node" || kind == "go") {
			c.Source = "Official releases"
			c.Choices = hostops.OfficialVersions(kind)
			c.Unavailable = len(c.Choices) == 0
		} else if !s.cfg.App.Separated && kind != "php" {
			c.Source = "Managed catalog"
			c.Choices = appendUniqueStrings(s.managedAvailableRuntimeVersions(kind, "recent"), s.managedAvailableRuntimeVersions(kind, "maintained")...)
		}
		if !dry && !c.Unavailable && len(c.Choices) == 0 {
			switch {
			case manager == "apt":
				c.Source = "APT repositories"
				c.Unavailable = apt == nil
				c.Choices = apt[kind]
			case s.cfg.App.Separated && manager == "dnf":
				c.Source = "DNF repositories"
				c.Unavailable = rpm == nil
				c.Choices = rpm[kind]
				sortVersionSeries(c.Choices, kind)
			case !s.cfg.App.Separated && (manager == "dnf" || manager == "yum"):
				c.Source = "System repositories"
				c.Choices = s.rhelAvailableRuntimeVersions(kind)
			default:
				c.Unavailable = true
			}
		}
		var nativePHP, phpSources []string
		if !dry && s.cfg.App.Separated {
			c.Updated = hostops.CatalogUpdated(kind)
			if kind == "python" || kind == "php" {
				extra := hostops.OfficialVersions(kind)
				if kind == "php" {
					nativePHP, phpSources = slices.Clone(c.Choices), extra
				}
				if len(extra) > 0 {
					if c.Source == "" {
						c.Source = "System"
					}
					c.Unavailable = false
					if kind == "python" {
						c.Source += " + Astral"
						c.Portable = map[string]bool{}
						for _, v := range extra {
							c.Portable[v] = true
						}
					} else {
						c.Source += " + PHP.net"
					}
					c.Choices = appendUniqueStrings(c.Choices, extra...)
					sortVersionSeries(c.Choices, kind)
				}
			}
		}
		if kind == "php" && !dry {
			fpm := s.PHPFPMVersions()
			for _, entry := range c.Entries {
				if !slices.Contains(fpm, phpSystemPackageVersion(entry.Version)) {
					c.MissingFPM = true
				}
			}
			var slots []string
			for v := range installed {
				slots = append(slots, v)
			}
			c.Choices = filterOutFullyInstalledPHPVersions(c.Choices, slots, fpm)
			if s.cfg.App.Separated {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				c.filterPHPBuilds(phpSources, func(v string) bool {
					p := hostops.Package{Kind: "php", Version: v}
					return p.RequiresPHPBuild(ctx, func() bool { return slices.Contains(nativePHP, v) })
				})
				cancel()
			}
			sortPHPVersions(c.Choices)
		} else {
			c.Choices = filterOutInstalledVersions(c.Choices, installed)
		}
		result[kind] = c
	}
	return result
}

// A repository may advertise a second CLI that would replace the native
// one. Only offer it when there is a verified alternative source build.
func (c *RuntimeCatalog) filterPHPBuilds(sources []string, needsBuild func(string) bool) {
	c.Builds = make(map[string]bool)
	c.Choices = slices.DeleteFunc(c.Choices, func(v string) bool {
		build := needsBuild(v)
		if build && !slices.Contains(sources, v) {
			return true
		}
		if build {
			c.Builds[v] = true
		}
		return false
	})
}

func (s *SettingsService) AvailableRuntimeVersions(kind string) []string {
	return s.RuntimeCatalogs(kind)[kind].Choices
}

// Only query names derived from the worker's fixed package plans. pkgnames
// alone also includes virtual packages and obsolete installed versions.
func aptRuntimeCandidates() map[string][]string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "apt-cache", args...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		return cmd.Output()
	}
	names, err := run("pkgnames")
	if err != nil {
		return nil
	}
	packages := map[string]bool{"nodejs": true}
	for line := range strings.Lines(string(names)) {
		name := strings.TrimSpace(line)
		p := runtimePackage(name, "")
		for _, pkg := range p.RequiredPackages() {
			packages[pkg] = true
		}
	}
	args := []string{"show", "--no-all-versions"}
	for pkg := range packages {
		args = append(args, pkg)
	}
	out, err := run(args...)
	if err != nil {
		return nil
	}
	return parseAPTRuntimeCandidates(string(out))
}

func parseAPTRuntimeCandidates(output string) map[string][]string {

	candidates := map[string]string{}
	for record := range strings.SplitSeq(output, "\n\n") {
		var name, version, file string
		for line := range strings.Lines(record) {
			field, value, _ := strings.Cut(line, ": ")
			switch field {
			case "Package":
				name = strings.TrimSpace(value)
			case "Version":
				version = strings.TrimSpace(value)
			case "Filename":
				file = strings.TrimSpace(value)
			}
		}
		if file != "" && version != "" {
			candidates[name] = version
		}
	}
	result := map[string][]string{}
	for name, version := range candidates {
		p := runtimePackage(name, version)
		required := p.RequiredPackages()
		if len(required) == 0 || slices.ContainsFunc(required, func(pkg string) bool { return candidates[pkg] == "" }) {
			continue
		}
		result[p.Kind] = append(result[p.Kind], p.Version)
	}
	for kind, items := range result {
		sortVersionSeries(items, kind)
	}
	return result
}

func runtimePackage(name, version string) hostops.Package {
	if name == "nodejs" {
		if m := aptNodeMajorRe.FindStringSubmatch(version); m != nil {
			return hostops.Package{Kind: "node", Version: "node" + m[1]}
		}
	}
	if m := aptPHPPkgRe.FindStringSubmatch(name); m != nil && m[2] == "cli" {
		return hostops.Package{Kind: "php", Version: m[1]}
	}
	if m := aptPythonPkgRe.FindStringSubmatch(name); m != nil {
		return hostops.Package{Kind: "python", Version: "python" + m[1]}
	}
	if m := aptGoPkgRe.FindStringSubmatch(name); m != nil {
		return hostops.Package{Kind: "go", Version: "go" + m[1]}
	}
	return hostops.Package{}
}

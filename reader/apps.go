package reader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// readCLIs finds every copy of each command line it looks for, under
// any of its commands, across the search folders. Copies that resolve to
// the same file are one copy.
func readCLIs(ctx context.Context, c Config, tools []Tool) []App {
	seen := map[string]bool{}
	var out []App
	for _, t := range tools {
		if t.Kind != KindCLI {
			continue
		}
		for _, command := range append([]string{t.Name}, t.Aliases...) {
			for _, dir := range c.Path {
				if dir == "" {
					continue
				}
				for _, file := range candidates(dir, command) {
					info, err := os.Stat(file)
					if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
						continue
					}
					real, err := filepath.EvalSymlinks(file)
					if err != nil {
						real = file
					}
					if seen[real] {
						continue
					}
					seen[real] = true
					out = append(out, App{Name: t.Name, Kind: KindCLI, Version: c.Version(ctx, file), Via: via(real)})
				}
			}
		}
	}
	return out
}

func candidates(dir, name string) []string {
	if runtime.GOOS == "windows" {
		return []string{filepath.Join(dir, name+".exe"), filepath.Join(dir, name+".cmd")}
	}
	return []string{filepath.Join(dir, name)}
}

// via says how a copy was installed, from where its file really is.
func via(real string) string {
	p := strings.ToLower(strings.ReplaceAll(real, `\`, "/"))
	switch {
	case strings.Contains(p, "/cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/linuxbrew/"):
		return "homebrew"
	case strings.Contains(p, "/node_modules/") || strings.Contains(p, "/appdata/roaming/npm/"):
		return "npm"
	case strings.Contains(p, "/.local/share/claude/") || strings.Contains(p, "/.claude/local/"):
		return "native"
	case strings.Contains(p, ".app/"):
		return "app"
	case strings.Contains(p, "/microsoft/winget/"):
		return "winget"
	}
	return "path"
}

var versionPattern = regexp.MustCompile(`\d+\.\d+(\.\d+)?([-+][0-9A-Za-z.-]+)?`)

// askVersion runs a command line with --version, for ten seconds at
// most, and keeps the first version in what it says.
func askVersion(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = append(os.Environ(), "DISABLE_AUTOUPDATER=1", "NO_COLOR=1")
	out, _ := cmd.Output()
	return versionPattern.FindString(string(out))
}

// Program is one install the operating system records: a macOS bundle,
// an entry among Windows' installed programs, or an MSIX package.
type Program struct {
	// Name is the name it shows: a bundle's name without .app, or an
	// installed program's display name.
	Name string
	// Package is an MSIX package's name, such as Microsoft.Copilot.
	Package string
	Version string
	// Via is how it was installed: app, installer, user-installer, or
	// msix.
	Via string
}

// readDesktop finds the desktop apps it looks for among the bundles in
// the applications folders and the programs the operating system
// records.
func readDesktop(c Config, tools []Tool) []App {
	var programs []Program
	for _, dir := range c.Applications {
		bundles, _ := filepath.Glob(filepath.Join(dir, "*.app"))
		for _, bundle := range bundles {
			if v, ok := bundleVersion(bundle); ok {
				programs = append(programs, Program{Name: strings.TrimSuffix(filepath.Base(bundle), ".app"), Version: v, Via: "app"})
			}
		}
	}
	programs = append(programs, c.Programs()...)
	seen := map[App]bool{}
	var out []App
	for _, p := range programs {
		for _, t := range tools {
			if t.Kind != KindDesktop || !isProgram(t, p) {
				continue
			}
			a := App{Name: t.Name, Kind: KindDesktop, Version: p.Version, Via: p.Via}
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
			break
		}
	}
	return out
}

// isProgram says whether a program is a copy of a desktop tool: its
// name, bare of a channel or a version, is one of the tool's names, or
// its package is named for one.
func isProgram(t Tool, p Program) bool {
	name := strings.ToLower(bareName(p.Name))
	pkg := strings.ToLower(p.Package)
	for _, n := range append([]string{t.Name}, t.Aliases...) {
		n = strings.ToLower(n)
		if name != "" && name == n {
			return true
		}
		compact := strings.ReplaceAll(n, " ", "")
		if pkg != "" && (pkg == n || pkg == compact || strings.HasSuffix(pkg, "."+compact)) {
			return true
		}
	}
	return false
}

var nameTail = regexp.MustCompile(`(?i)\s*(\([^()]*\)|v?\d+(\.\d+)+\S*|version)\s*$`)

// bareName is a program's name without the channel, scope, architecture,
// or version installers put after it: "T3 Code (Nightly)" is T3 Code,
// "Ollama version 0.5.7" is Ollama.
func bareName(name string) string {
	for {
		cut := nameTail.ReplaceAllString(name, "")
		if cut == name || cut == "" {
			return strings.TrimSpace(name)
		}
		name = cut
	}
}

var plistVersion = regexp.MustCompile(`<key>CFBundleShortVersionString</key>\s*<string>([^<]*)</string>`)

// bundleVersion reads a macOS bundle's version from its Info.plist, as
// XML, else through plutil for a binary one.
func bundleVersion(bundle string) (string, bool) {
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	b, err := os.ReadFile(plist)
	if err != nil {
		return "", false
	}
	if m := plistVersion.FindSubmatch(b); m != nil {
		return string(m[1]), true
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", plist).Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

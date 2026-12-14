package reader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// readCLIs finds every copy of each agent command line, and of each one
// the settings name, across the search folders. Copies that resolve to
// the same file are one copy.
func readCLIs(ctx context.Context, c Config) []App {
	names := append(append([]string{}, AgentCLIs...), c.CLIs...)
	seen := map[string]bool{}
	var out []App
	for _, name := range names {
		if seen["name:"+name] {
			continue
		}
		seen["name:"+name] = true
		for _, dir := range c.Path {
			if dir == "" {
				continue
			}
			for _, file := range candidates(dir, name) {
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
				out = append(out, App{Name: name, Kind: "cli", Version: c.Version(ctx, file), Via: via(real)})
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

// desktopApps are the agent desktop apps a report looks for, by the name
// their bundle or folder carries.
var desktopApps = []string{"Claude", "ChatGPT", "Codex", "T3 Code", "Cursor", "Windsurf"}

// readDesktop finds the agent desktop apps in the applications folders:
// macOS bundles by their Info.plist, and on Windows the per-user installs
// that keep a version in a folder or a package file.
func readDesktop(c Config) []App {
	var out []App
	for _, dir := range c.Applications {
		bundles, _ := filepath.Glob(filepath.Join(dir, "*.app"))
		for _, bundle := range bundles {
			name := desktopName(strings.TrimSuffix(filepath.Base(bundle), ".app"))
			if name == "" {
				continue
			}
			if v, ok := bundleVersion(bundle); ok {
				out = append(out, App{Name: name, Kind: "desktop", Version: v, Via: "app"})
			}
		}
		if v, ok := squirrelVersion(filepath.Join(dir, "AnthropicClaude")); ok {
			out = append(out, App{Name: "Claude", Kind: "desktop", Version: v, Via: "app"})
		}
		var pkg struct {
			Version string `json:"version"`
		}
		if readJSON(filepath.Join(dir, "cursor", "resources", "app", "package.json"), &pkg) {
			out = append(out, App{Name: "Cursor", Kind: "desktop", Version: pkg.Version, Via: "app"})
		}
	}
	return out
}

// desktopName is the agent app a bundle is, by its name or its name and
// a channel in brackets ("T3 Code (Nightly)"), or empty.
func desktopName(bundle string) string {
	for _, name := range desktopApps {
		if bundle == name || strings.HasPrefix(bundle, name+" (") {
			return name
		}
	}
	return ""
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

// squirrelVersion reads the newest app-<version> folder of a Squirrel
// install on Windows.
func squirrelVersion(dir string) (string, bool) {
	found, _ := filepath.Glob(filepath.Join(dir, "app-*"))
	if len(found) == 0 {
		return "", false
	}
	sort.Strings(found)
	return strings.TrimPrefix(filepath.Base(found[len(found)-1]), "app-"), true
}

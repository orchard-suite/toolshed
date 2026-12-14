package reader

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"
	"unicode/utf8"
)

// Config says where to look. Every field has a default that reads the
// person's own machine; tests set them to a folder of their own.
type Config struct {
	// Home is the person's home folder. Empty is the current user's.
	Home string
	// Managed is the folder an administrator's Claude Code settings live
	// in. Empty is the operating system's.
	Managed string
	// Path are the folders searched for command lines. Nil is PATH and
	// the folders installers put agent command lines in.
	Path []string
	// Applications are the folders searched for desktop apps. Nil is the
	// operating system's.
	Applications []string
	// CLIs are more command lines to look for, beside the agent ones.
	CLIs []string
	// Version asks a command line its version. Nil runs it with
	// --version.
	Version func(ctx context.Context, path string) string
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
}

// AgentCLIs are the agent command lines every report looks for.
var AgentCLIs = []string{"claude", "codex", "gemini", "copilot", "cursor-agent", "opencode", "amp"}

// Read reads what the machine holds for its agents. A file that is not
// there is a harness that is not installed; a file it cannot parse is
// left out, so one broken file never hides the rest.
func Read(ctx context.Context, c Config) (Report, error) {
	c = c.withDefaults()
	r := Report{ScannedAt: c.Now().UTC().Truncate(time.Second), OS: runtime.GOOS}
	readClaude(c, &r)
	readCodex(c, &r)
	readMCPFile(Gemini, filepath.Join(c.Home, ".gemini", "settings.json"), &r)
	readMCPFile(Cursor, filepath.Join(c.Home, ".cursor", "mcp.json"), &r)
	r.Apps = append(readCLIs(ctx, c), readDesktop(c)...)
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	r.sort()
	r.cap()
	return r, nil
}

func (c Config) withDefaults() Config {
	if c.Home == "" {
		c.Home, _ = os.UserHomeDir()
	}
	if c.Managed == "" {
		c.Managed = managedDir()
	}
	if c.Path == nil {
		c.Path = defaultPath(c.Home)
	}
	if c.Applications == nil {
		c.Applications = defaultApplications(c.Home)
	}
	if c.Version == nil {
		c.Version = askVersion
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

func managedDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	case "windows":
		return `C:\Program Files\ClaudeCode`
	default:
		return "/etc/claude-code"
	}
}

func defaultPath(home string) []string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	dirs = append(dirs,
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".claude", "local"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
	)
	switch runtime.GOOS {
	case "darwin":
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	case "windows":
		if v := os.Getenv("APPDATA"); v != "" {
			dirs = append(dirs, filepath.Join(v, "npm"))
		}
	default:
		dirs = append(dirs, "/usr/local/bin")
	}
	return dirs
}

func defaultApplications(home string) []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications", filepath.Join(home, "Applications")}
	case "windows":
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return []string{v, filepath.Join(v, "Programs")}
		}
	}
	return []string{}
}

func (r *Report) sort() {
	sort.SliceStable(r.Apps, func(i, j int) bool {
		a, b := r.Apps[i], r.Apps[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Via < b.Via
	})
	sort.SliceStable(r.Plugins, func(i, j int) bool {
		a, b := r.Plugins[i], r.Plugins[j]
		if a.Harness != b.Harness {
			return a.Harness < b.Harness
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Marketplace != b.Marketplace {
			return a.Marketplace < b.Marketplace
		}
		return a.Scope < b.Scope
	})
	sort.SliceStable(r.Marketplaces, func(i, j int) bool {
		return r.Marketplaces[i].Harness+"\x00"+r.Marketplaces[i].Name < r.Marketplaces[j].Harness+"\x00"+r.Marketplaces[j].Name
	})
	sort.SliceStable(r.Skills, func(i, j int) bool {
		return r.Skills[i].Harness+"\x00"+r.Skills[i].Name < r.Skills[j].Harness+"\x00"+r.Skills[j].Name
	})
	sort.SliceStable(r.Agents, func(i, j int) bool {
		return r.Agents[i].Harness+"\x00"+r.Agents[i].Name < r.Agents[j].Harness+"\x00"+r.Agents[j].Name
	})
	sort.SliceStable(r.MCPServers, func(i, j int) bool {
		a, b := r.MCPServers[i], r.MCPServers[j]
		if a.Harness+"\x00"+a.Name != b.Harness+"\x00"+b.Name {
			return a.Harness+"\x00"+a.Name < b.Harness+"\x00"+b.Name
		}
		return a.Scope < b.Scope
	})
}

func (r *Report) cap() {
	for i := range r.Apps {
		a := &r.Apps[i]
		clip(&a.Name, &a.Kind, &a.Version, &a.Via)
	}
	for i := range r.Plugins {
		p := &r.Plugins[i]
		clip(&p.Harness, &p.Name, &p.Marketplace, &p.Version, &p.Scope, &p.Commit)
	}
	for i := range r.Marketplaces {
		m := &r.Marketplaces[i]
		clip(&m.Harness, &m.Name, &m.Source)
	}
	for i := range r.Skills {
		s := &r.Skills[i]
		clip(&s.Harness, &s.Name, &s.Version, &s.Digest)
	}
	for i := range r.Agents {
		a := &r.Agents[i]
		clip(&a.Harness, &a.Name, &a.Digest)
	}
	for i := range r.MCPServers {
		m := &r.MCPServers[i]
		clip(&m.Harness, &m.Name, &m.Transport, &m.Host, &m.Scope)
	}
	r.Apps = capped(r.Apps)
	r.Plugins = capped(r.Plugins)
	r.Marketplaces = capped(r.Marketplaces)
	r.Skills = capped(r.Skills)
	r.Agents = capped(r.Agents)
	r.MCPServers = capped(r.MCPServers)
}

// clip cuts each string to MaxString bytes, on a character boundary, so
// one long value never costs the whole report.
func clip(fields ...*string) {
	for _, f := range fields {
		if len(*f) <= MaxString {
			continue
		}
		cut := MaxString
		for cut > 0 && !utf8.RuneStart((*f)[cut]) {
			cut--
		}
		*f = (*f)[:cut]
	}
}

// capped holds a list to MaxItems, and makes a nil list empty so the
// report always carries every list.
func capped[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	if len(s) > MaxItems {
		return s[:MaxItems]
	}
	return s
}

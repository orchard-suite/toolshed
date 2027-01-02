package reader

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/orchard-suite/toolshed/reader/keep"
)

// readClaude reads Claude Code's own records: the plugins it installed
// and which are on, the marketplaces it knows, the skills and agents in
// the person's folder, and the MCP servers wired outside a plugin.
func readClaude(c Config, r *Report) {
	dir := filepath.Join(c.Home, ".claude")
	enabled := map[string]bool{}
	for _, f := range []string{filepath.Join(dir, "settings.json"), filepath.Join(c.Managed, "managed-settings.json")} {
		var s struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		}
		if readJSON(f, &s) {
			for k, on := range s.EnabledPlugins {
				if on {
					enabled[k] = true
				}
			}
		}
	}
	kept := readKept(c.Kept, dir, enabled)
	r.Plugins = append(r.Plugins, kept...)
	var installed struct {
		Plugins map[string][]struct {
			Scope   string `json:"scope"`
			Version string `json:"version"`
			Commit  string `json:"gitCommitSha"`
		} `json:"plugins"`
	}
	if readJSON(filepath.Join(dir, "plugins", "installed_plugins.json"), &installed) {
		for key, installs := range installed.Plugins {
			name, marketplace, _ := strings.Cut(key, "@")
			if name == "" || (marketplace == keep.Market && len(kept) > 0) {
				continue
			}
			for _, i := range installs {
				r.Plugins = append(r.Plugins, Plugin{
					Harness: ClaudeCode, Name: name, Marketplace: marketplace, Version: i.Version,
					Scope: orDefault(i.Scope, "user"), Enabled: enabled[key], Commit: i.Commit,
				})
			}
		}
	}
	var known map[string]struct {
		Source struct {
			Source string `json:"source"`
			Repo   string `json:"repo"`
			URL    string `json:"url"`
		} `json:"source"`
	}
	if readJSON(filepath.Join(dir, "plugins", "known_marketplaces.json"), &known) {
		for name, m := range known {
			r.Marketplaces = append(r.Marketplaces, Marketplace{Harness: ClaudeCode, Name: name, Source: marketplaceSource(m.Source.Source, m.Source.Repo, m.Source.URL)})
		}
	}
	r.Skills = append(r.Skills, readSkills(ClaudeCode, filepath.Join(dir, "skills"))...)
	r.Agents = append(r.Agents, readAgents(ClaudeCode, filepath.Join(dir, "agents"))...)

	var user struct {
		MCPServers map[string]mcpEntry `json:"mcpServers"`
		Projects   map[string]struct {
			MCPServers map[string]mcpEntry `json:"mcpServers"`
		} `json:"projects"`
	}
	if readJSON(filepath.Join(c.Home, ".claude.json"), &user) {
		for name, e := range user.MCPServers {
			r.MCPServers = append(r.MCPServers, e.server(ClaudeCode, name, "user"))
		}
		// A server wired the same way in several projects is one server.
		local := map[MCPServer]bool{}
		for _, p := range user.Projects {
			for name, e := range p.MCPServers {
				local[e.server(ClaudeCode, name, "local")] = true
			}
		}
		for s := range local {
			r.MCPServers = append(r.MCPServers, s)
		}
	}
	var managed struct {
		MCPServers map[string]mcpEntry `json:"mcpServers"`
	}
	if readJSON(filepath.Join(c.Managed, "managed-mcp.json"), &managed) {
		for name, e := range managed.MCPServers {
			r.MCPServers = append(r.MCPServers, e.server(ClaudeCode, name, "managed"))
		}
	}
}

// readKept reads the plugins Tender keeps, and writes into enabled which
// of every plugin on the estate's list are on.
func readKept(dir, claude string, enabled map[string]bool) []Plugin {
	if dir == "" {
		return nil
	}
	s, err := keep.Load(dir)
	if err != nil {
		return nil
	}
	var l keep.List
	if json.Unmarshal(s.List, &l) != nil {
		return nil
	}
	for name, on := range s.Plugins(&l, keep.Copies(claude)) {
		enabled[name] = on
	}
	var out []Plugin
	for id, p := range s.Placed {
		if name, ok := strings.CutPrefix(id, keep.Plugin+"/"); ok {
			out = append(out, Plugin{Harness: ClaudeCode, Name: name, Marketplace: keep.Market, Version: p.Version, Scope: "managed", Enabled: enabled[name+"@"+keep.Market]})
		}
	}
	return out
}

// mcpEntry is one server in Claude Code's wiring. Only its transport and
// where it points are read; its arguments, environment, and headers
// never are.
type mcpEntry struct {
	Type    string `json:"type"`
	URL     string `json:"url"`
	Command string `json:"command"`
	// HTTPURL is Gemini CLI's streamable HTTP address; its url is SSE.
	HTTPURL string `json:"httpUrl"`
}

func (e mcpEntry) server(harness, name, scope string) MCPServer {
	url, transport := e.URL, e.Type
	switch {
	case transport != "":
	case e.HTTPURL != "":
		url, transport = e.HTTPURL, "http"
	case e.URL != "" && harness == Gemini:
		transport = "sse"
	case e.URL != "":
		transport = "http"
	default:
		transport = "stdio"
	}
	host := urlHost(url)
	if transport == "stdio" {
		host = commandName(e.Command)
	}
	return MCPServer{Harness: harness, Name: name, Transport: transport, Host: host, Scope: scope}
}

// readMCPFile reads the MCP servers a harness keeps in one JSON file in
// Claude Code's shape: Gemini CLI's settings and Cursor's mcp.json.
func readMCPFile(harness, path string, r *Report) {
	var f struct {
		MCPServers map[string]mcpEntry `json:"mcpServers"`
	}
	if !readJSON(path, &f) {
		return
	}
	for name, e := range f.MCPServers {
		r.MCPServers = append(r.MCPServers, e.server(harness, name, "user"))
	}
}

// marketplaceSource names where a marketplace comes from with no path on
// this machine and no credential.
func marketplaceSource(kind, repo, raw string) string {
	switch kind {
	case "github":
		return "github:" + strings.ToLower(repo)
	case "git":
		return "git:" + repoAddress(raw)
	case "url":
		return "url:" + urlHost(raw)
	case "directory", "file":
		return "directory"
	}
	return kind
}

// repoAddress is host/path of a git remote, with no user and no .git.
func repoAddress(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return strings.ToLower(u.Hostname() + strings.TrimSuffix(u.Path, ".git"))
	}
	// scp form: git@host:owner/name.git
	if at := strings.LastIndex(raw, "@"); at >= 0 {
		raw = raw[at+1:]
	}
	host, path, ok := strings.Cut(raw, ":")
	if !ok {
		return ""
	}
	return strings.ToLower(host + "/" + strings.TrimSuffix(path, ".git"))
}

func urlHost(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// commandName is a command's base name, with no folder and no extension
// Windows adds.
func commandName(cmd string) string {
	if cmd == "" {
		return ""
	}
	base := filepath.Base(strings.ReplaceAll(cmd, `\`, "/"))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(strings.ToLower(base), ext)
	}
	return base
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

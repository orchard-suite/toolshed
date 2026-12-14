package reader

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// readCodex reads Codex's MCP servers from its config.toml and the skills
// in its folder.
func readCodex(c Config, r *Report) {
	dir := filepath.Join(c.Home, ".codex")
	r.Skills = append(r.Skills, readSkills(Codex, filepath.Join(dir, "skills"))...)
	f, err := os.Open(filepath.Join(dir, "config.toml"))
	if err != nil {
		return
	}
	defer f.Close()
	r.MCPServers = append(r.MCPServers, codexServers(bufio.NewScanner(f))...)
}

// codexServers reads each [mcp_servers.<name>] table's command or url.
// It reads only those two keys, so it needs no full TOML parser; a
// nested table such as [mcp_servers.<name>.env] is skipped whole.
func codexServers(s *bufio.Scanner) []MCPServer {
	var out []MCPServer
	cur := -1
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "[") {
			cur = -1
			table := strings.Trim(line, "[] ")
			rest, ok := strings.CutPrefix(table, "mcp_servers.")
			if !ok {
				continue
			}
			name, nested := tomlKey(rest)
			if name == "" || nested {
				continue
			}
			out = append(out, MCPServer{Harness: Codex, Name: name, Transport: "stdio", Scope: "user"})
			cur = len(out) - 1
			continue
		}
		if cur < 0 {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "command":
			out[cur].Transport, out[cur].Host = "stdio", commandName(v)
		case "url":
			out[cur].Transport, out[cur].Host = "http", urlHost(v)
		}
	}
	return out
}

// tomlKey reads the first key of a dotted TOML key, quoted or bare, and
// says whether more keys follow it.
func tomlKey(s string) (string, bool) {
	if strings.HasPrefix(s, `"`) {
		end := strings.Index(s[1:], `"`)
		if end < 0 {
			return "", false
		}
		return s[1 : end+1], len(s) > end+2
	}
	name, _, nested := strings.Cut(s, ".")
	return name, nested
}

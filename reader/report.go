package reader

import "time"

// Report is what Read found. Version 1 has every field but Host.
type Report struct {
	ScannedAt time.Time `json:"scannedAt"`
	// OS is the operating system: darwin, linux, or windows.
	OS string `json:"os"`
	// Host is the machine's host name, from version 2.
	Host         string        `json:"host,omitempty"`
	Apps         []App         `json:"apps"`
	Plugins      []Plugin      `json:"plugins"`
	Marketplaces []Marketplace `json:"marketplaces"`
	Skills       []Skill       `json:"skills"`
	Agents       []Agent       `json:"agents"`
	MCPServers   []MCPServer   `json:"mcpServers"`
}

// Harnesses an item can belong to.
const (
	ClaudeCode = "claude_code"
	Codex      = "codex"
	Gemini     = "gemini"
	Cursor     = "cursor"
)

// Harnesses is every harness a report names.
var Harnesses = []string{ClaudeCode, Codex, Gemini, Cursor}

// App is one copy of an AI agent or assistant app or command line. Two
// copies of one app are two entries with the same name.
type App struct {
	Name string `json:"name"`
	// Kind is cli or desktop.
	Kind    string `json:"kind"`
	Version string `json:"version"`
	// Via says how the copy was installed. A command line: homebrew, npm,
	// native, app, winget, or path when nothing tells. A desktop app: app
	// for a macOS bundle; on Windows, installer for every person,
	// user-installer for one, or msix for a Store or MSIX package.
	Via string `json:"via"`
}

// Plugin is one plugin a harness has installed.
type Plugin struct {
	Harness     string `json:"harness"`
	Name        string `json:"name"`
	Marketplace string `json:"marketplace"`
	Version     string `json:"version"`
	// Scope is user, project, local, or managed.
	Scope   string `json:"scope"`
	Enabled bool   `json:"enabled"`
	// Commit is the git commit it was installed from, when the harness
	// keeps one.
	Commit string `json:"commit,omitempty"`
}

// Marketplace is one marketplace a harness knows.
type Marketplace struct {
	Harness string `json:"harness"`
	Name    string `json:"name"`
	// Source is github:<owner>/<repo>, git:<host>/<path>, url:<host>, or
	// directory.
	Source string `json:"source"`
}

// Skill is a skill placed outside any plugin.
type Skill struct {
	Harness string `json:"harness"`
	Name    string `json:"name"`
	// Version is the version its front matter states, or the one
	// Toolshed's installer recorded when it placed it; empty for neither.
	Version string `json:"version,omitempty"`
	// Digest is sha256:<hex> of its SKILL.md.
	Digest string `json:"digest"`
}

// Agent is a subagent definition placed outside any plugin.
type Agent struct {
	Harness string `json:"harness"`
	Name    string `json:"name"`
	Digest  string `json:"digest"`
}

// MCPServer is one MCP server a harness is wired to outside a plugin.
type MCPServer struct {
	Harness string `json:"harness"`
	Name    string `json:"name"`
	// Transport is stdio, http, or sse.
	Transport string `json:"transport"`
	// Host is the server's host for http and sse, and the command's base
	// name for stdio.
	Host string `json:"host"`
	// Scope is user, local, or managed.
	Scope string `json:"scope"`
}

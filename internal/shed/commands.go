package shed

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// started is how a harness starts a command it is given.
type started int

const (
	byShell started = iota // a command line for sh on a Mac, cmd on Windows
	byBash                 // a command line for sh on a Mac, Git Bash on Windows
	byPath                 // one program, with no shell
)

// command is one a harness runs, and where its settings name it.
type command struct {
	at, line string
	how      started
}

// helperKeys are the settings, of Claude Code and of Codex, whose value is
// a command line. Every other command sits under a key named command.
var helperKeys = []string{
	"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "customHeadersHelper",
	"gcpAuthRefresh", "otelHeadersHelper", "proxyAuthHelper",
	"headers_helper", "http_headers_helper",
}

// commandsIn finds every command in a harness's settings on a system.
func commandsIn(at string, v any, s System) []command {
	var out []command
	switch t := v.(type) {
	case []any:
		for i, e := range t {
			out = append(out, commandsIn(fmt.Sprintf("%s[%d]", at, i), e, s)...)
		}
	case []map[string]any: // how a TOML document's array of tables reads
		for i, e := range t {
			out = append(out, commandsIn(fmt.Sprintf("%s[%d]", at, i), e, s)...)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			p := at + "." + k
			line, text := t[k].(string)
			switch {
			case k == "env":
			case k == "command" && text:
				own, key := windowsCommand(t)
				if s == Windows && key != "" {
					p, line = at+"."+key, own
				}
				how := byPath
				if _, args := t["args"]; t["type"] == "command" && !args {
					how = byBash
				}
				out = append(out, command{p, line, how})
			case slices.Contains(helperKeys, k) && text:
				out = append(out, command{p, line, byShell})
			case k == "processWrapper" && text && s == Mac: // Claude Code ignores it on Windows
				out = append(out, command{p, line, byShell})
			case k == "notify":
				if argv, _ := t[k].([]any); len(argv) > 0 {
					if program, ok := argv[0].(string); ok {
						out = append(out, command{p + "[0]", program, byPath})
					}
				}
			default:
				out = append(out, commandsIn(p, t[k], s)...)
			}
		}
	}
	return out
}

// windowsCommand is the command a Codex hook names for Windows alone, and
// the key it is under.
func windowsCommand(hook map[string]any) (line, key string) {
	for _, k := range []string{"commandWindows", "command_windows"} {
		if own, ok := hook[k].(string); ok {
			return own, k
		}
	}
	return "", ""
}

var (
	windowsPath = regexp.MustCompile(`^([A-Za-z]:[\\/]|\\\\)`)
	// gitBashPath is an absolute path Git Bash has on Windows.
	gitBashPath = regexp.MustCompile(`^/([A-Za-z]|bin|usr/bin)/`)
	program     = regexp.MustCompile(`(?i)^[a-z]:[\\/][^"':]*?\.(exe|cmd|bat|com)\b`)
	programDir  = regexp.MustCompile(`(?i)^[a-z]:[\\/]program files`)
)

// fault says why a system cannot start the command, or nothing. It names
// the program alone: the rest of the line may hold anything.
func (c command) fault(s System) string {
	line := strings.TrimSpace(c.line)
	path := strings.TrimLeft(line, `"'`)
	quoted := path != line
	name := path
	if i := strings.IndexAny(name, `"'`); quoted && i >= 0 {
		name = name[:i]
	} else if f := strings.Fields(name); !quoted && c.how != byPath && len(f) > 0 {
		name = f[0]
	}
	switch {
	case s == Mac && windowsPath.MatchString(path):
		return fmt.Sprintf("names %s, a path only Windows has", name)
	case s == Windows && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") &&
		(c.how != byBash || !gitBashPath.MatchString(path)):
		return fmt.Sprintf("names %s, a path Windows does not have", name)
	case quoted && c.how == byPath:
		return "starts with a quote, and no shell reads it: give the path as it is, and what follows it as args"
	case s == Windows && !quoted && c.how != byPath && spaced(path):
		return fmt.Sprintf("is cut at its first space, so it runs %s: put the program's path in double quotes", name)
	}
	return ""
}

// spaced is whether the path of a command line's program holds a space.
func spaced(line string) bool {
	return programDir.MatchString(line) || strings.ContainsAny(program.FindString(line), " \t")
}

// Warnings names each command a laptop would be told to run that its
// system cannot start. They are no reason to refuse the shed: one that
// holds such a command already is still rendered, so it can be mended
// after an upgrade.
func (s *Shed) Warnings() []Issue {
	in := s.Installers.Intune
	if in == nil {
		return nil
	}
	const p = "installers.intune"
	var out []Issue
	for _, sys := range []System{Mac, Windows} {
		own := "macSettings or macCodex"
		if sys == Windows {
			own = "windowsSettings or windowsCodex"
		}
		base := in.SettingsOn(sys)
		everyone := commandsIn("settings", base, sys)
		for _, c := range everyone {
			if f := c.fault(sys); f != "" {
				out = append(out, Issue{Path: p, Message: fmt.Sprintf("on %s, %s %s; what differs by system goes under %s", sys, c.at, f, strings.Fields(own)[0])})
			}
		}
		for i, r := range in.SettingsRings {
			cs := commandsIn("settings", r.SettingsOn(sys, base), sys)
			// The base's own are named once, above.
			cs = slices.DeleteFunc(cs, func(c command) bool { return slices.Contains(everyone, c) })
			if doc, err := r.CodexOn(sys); err == nil && doc != "" {
				tables, _ := codexTables(doc)
				cs = append(cs, commandsIn("codex", tables, sys)...)
			}
			for _, c := range cs {
				if f := c.fault(sys); f != "" {
					out = append(out, Issue{Path: fmt.Sprintf("%s.settingsRings[%d]", p, i), Message: fmt.Sprintf("on %s, %s %s; what differs by system goes under %s", sys, c.at, f, own)})
				}
			}
		}
	}
	return out
}

package reader

import "strings"

// Tool is one thing a report looks for: a command line by its command, or
// a desktop app by the names its install goes by.
type Tool struct {
	// Name is the name a report gives each copy: a command line's command,
	// or a desktop app's name.
	Name string `json:"name"`
	// Kind is cli or desktop.
	Kind string `json:"kind"`
	// Aliases are other names the tool is installed under: more commands
	// for a command line; for a desktop app, the names of its bundle, its
	// entry among the installed programs, or its MSIX package.
	Aliases []string `json:"aliases,omitempty"`
}

// The kinds of Tool.
const (
	KindCLI     = "cli"
	KindDesktop = "desktop"
)

// Known are the AI agent and assistant tools every report looks for.
// Toolshed's answer to the reader adds the estate's own beside them.
var Known = []Tool{
	{Name: "claude", Kind: KindCLI},
	{Name: "codex", Kind: KindCLI},
	{Name: "gemini", Kind: KindCLI},
	{Name: "copilot", Kind: KindCLI},
	{Name: "cursor-agent", Kind: KindCLI},
	{Name: "opencode", Kind: KindCLI},
	{Name: "amp", Kind: KindCLI},
	{Name: "grok", Kind: KindCLI},
	{Name: "ollama", Kind: KindCLI},
	{Name: "lms", Kind: KindCLI},
	{Name: "aider", Kind: KindCLI},
	{Name: "goose", Kind: KindCLI},
	{Name: "qwen", Kind: KindCLI},
	{Name: "crush", Kind: KindCLI},
	{Name: "droid", Kind: KindCLI},
	{Name: "kiro-cli", Kind: KindCLI},
	{Name: "auggie", Kind: KindCLI},
	{Name: "cline", Kind: KindCLI},
	{Name: "kimi", Kind: KindCLI},

	{Name: "Claude", Kind: KindDesktop, Aliases: []string{"AnthropicClaude"}},
	{Name: "ChatGPT", Kind: KindDesktop, Aliases: []string{"OpenAI.ChatGPT-Desktop"}},
	{Name: "ChatGPT Atlas", Kind: KindDesktop},
	{Name: "Codex", Kind: KindDesktop},
	{Name: "T3 Code", Kind: KindDesktop},
	{Name: "Cursor", Kind: KindDesktop},
	{Name: "Windsurf", Kind: KindDesktop},
	{Name: "Microsoft Copilot", Kind: KindDesktop, Aliases: []string{"Copilot", "Microsoft.Copilot"}},
	{Name: "Microsoft 365 Copilot", Kind: KindDesktop, Aliases: []string{"Microsoft.MicrosoftOfficeHub"}},
	{Name: "GitHub Copilot for Xcode", Kind: KindDesktop},
	{Name: "Gemini", Kind: KindDesktop},
	{Name: "Antigravity", Kind: KindDesktop},
	{Name: "Grok", Kind: KindDesktop},
	{Name: "Perplexity", Kind: KindDesktop},
	{Name: "Comet", Kind: KindDesktop},
	{Name: "Ollama", Kind: KindDesktop},
	{Name: "LM Studio", Kind: KindDesktop},
	{Name: "OpenCode", Kind: KindDesktop},
	{Name: "Kiro", Kind: KindDesktop},
	{Name: "Trae", Kind: KindDesktop},
	{Name: "Goose", Kind: KindDesktop},
	{Name: "Jan", Kind: KindDesktop},
	{Name: "GPT4All", Kind: KindDesktop},
	{Name: "Msty", Kind: KindDesktop},
	{Name: "AnythingLLM", Kind: KindDesktop},
	{Name: "Poe", Kind: KindDesktop},
	{Name: "Warp", Kind: KindDesktop},
}

// lookFor is Known with more beside it, one tool per kind and name: a
// name listed twice keeps its first spelling and takes every alias.
func lookFor(more []Tool) []Tool {
	out := []Tool{}
	at := map[string]int{}
	for _, t := range append(append([]Tool{}, Known...), more...) {
		if t.Name == "" || (t.Kind != KindCLI && t.Kind != KindDesktop) {
			continue
		}
		k := t.Kind + "\x00" + strings.ToLower(t.Name)
		if i, ok := at[k]; ok {
			out[i].Aliases = append(append([]string{}, out[i].Aliases...), t.Aliases...)
			continue
		}
		at[k] = len(out)
		out = append(out, t)
	}
	return out
}

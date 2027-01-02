package shed

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Words are what a person reads for a tool, in place of its id. They are
// for whoever holds it, not for the people who run it: a hub shows them
// beside the app's own logo.
type Words struct {
	// Tool is the name people know it by: one name for a plugin, a program,
	// and a shelf tool that share it.
	Tool string `yaml:"tool" json:"tool"`
	// Title is its name as people say it: Azure DevOps.
	Title string `yaml:"title,omitempty" json:"title,omitempty"`
	// About is one plain sentence on what it does for them.
	About string `yaml:"about,omitempty" json:"about,omitempty"`
	// App is the app it works in, by the id a hub knows that app's logo by
	// (outlook, or azure-devops), or by its web address where the hub knows
	// no such app (till.example.com).
	App string `yaml:"app,omitempty" json:"app,omitempty"`
}

const (
	titleMost = 40
	aboutMost = 120
)

var appID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*(\.[a-z0-9]+(-[a-z0-9]+)*)*$`)

// checkWords names what is wrong with what people read for the tools.
func (s *Shed) checkWords() Invalid {
	known := map[string]bool{}
	for _, t := range s.Tools {
		known[strings.ToLower(t.Name)] = true
	}
	for _, r := range s.Shelf {
		known[strings.ToLower(r.Tool)] = true
	}
	for _, p := range s.Packs {
		for _, t := range p.Shelf {
			known[strings.ToLower(t.Tool)] = true
		}
	}
	var out Invalid
	line := func(path, v string, most int) {
		if strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n") || utf8.RuneCountInString(v) > most {
			out = append(out, Issue{Path: path, Message: fmt.Sprintf("must be one line of %d characters or fewer, with no space at its ends", most)})
		}
	}
	seen := []string{}
	for i, w := range s.Words {
		p := fmt.Sprintf("words[%d]", i)
		id := strings.ToLower(w.Tool)
		switch {
		case id == "":
			out = append(out, Issue{Path: p + ".tool", Message: "is required"})
		case !known[id]:
			out = append(out, Issue{Path: p + ".tool", Message: fmt.Sprintf("names %q, which the shed does not hold", w.Tool)})
		case slices.Contains(seen, id):
			out = append(out, Issue{Path: p + ".tool", Message: fmt.Sprintf("%q is listed twice", w.Tool)})
		}
		seen = append(seen, id)
		if w.Title == "" && w.About == "" && w.App == "" {
			out = append(out, Issue{Path: p, Message: "says a title, what it is about, or its app"})
		}
		line(p+".title", w.Title, titleMost)
		line(p+".about", w.About, aboutMost)
		if w.App != "" && !appID.MatchString(w.App) {
			out = append(out, Issue{Path: p + ".app", Message: "must be an app's id, such as azure-devops, or its web address with no https, such as till.example.com"})
		}
	}
	return out
}

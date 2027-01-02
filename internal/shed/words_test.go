package shed

import (
	"strings"
	"testing"
)

func TestWordsForAToolTheShedDoesNotHoldAreRefused(t *testing.T) {
	const base = `
version: 1
marketplaces: []
tools:
  - {name: pulse, kind: cli, source: "github:acme/pulse", version: 1.0.0}
packs:
  - name: everyone
    targets: [session]
    shelf: [{tool: mail, level: read}]
    rings: [{name: all}]
words:
`
	s, err := Parse([]byte(base + "  - {tool: mail, title: Mail, about: Reads your mail and writes drafts., app: outlook}\n  - {tool: pulse, about: Counts what you use., app: till.example.com}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Words) != 2 || s.Words[0].App != "outlook" {
		t.Fatalf("words = %+v", s.Words)
	}
	for bad, want := range map[string]string{
		"  - {tool: fax, title: Fax}\n":                                   "words[0].tool: names \"fax\"",
		"  - {tool: mail, title: Mail}\n  - {tool: Mail, title: Post}\n":  "words[1].tool: \"Mail\" is listed twice",
		"  - {tool: mail}\n":                                              "words[0]: says a title",
		"  - {tool: mail, app: The Mail App}\n":                           "words[0].app: must be",
		"  - {tool: mail, app: https://till.example.com}\n":               "words[0].app: must be",
		"  - {tool: mail, about: \"" + strings.Repeat("a", 121) + "\"}\n": "words[0].about: must be one line of 120",
	} {
		if _, err := Parse([]byte(base + bad)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", bad, err, want)
		}
	}
}

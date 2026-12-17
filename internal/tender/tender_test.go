package tender

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/reader"
)

func TestParse(t *testing.T) {
	ok := `{"scannedAt":"2026-01-01T00:00:00Z","os":"darwin","apps":[],"plugins":[],"marketplaces":[],"skills":[],"agents":[],"mcpServers":[]}`
	if _, err := Parse(1, json.RawMessage(ok)); err != nil {
		t.Fatal(err)
	}
	long := strings.Replace(ok, `"darwin"`, `"`+strings.Repeat("x", MaxString+1)+`"`, 1)
	if _, err := Parse(1, json.RawMessage(long)); err == nil {
		t.Error("a string over the limit is refused")
	}
	many := make([]reader.Skill, reader.MaxItems+1)
	b, _ := json.Marshal(reader.Report{Skills: many})
	if _, err := Parse(1, b); err == nil {
		t.Error("a list over the cap is refused")
	}
	if _, err := Parse(1, json.RawMessage(strings.Replace(ok, `"os"`, `"home":"/x","os"`, 1))); err == nil {
		t.Error("a field version 1 lacks is refused")
	}
}

func TestParseHost(t *testing.T) {
	withHost := `{"scannedAt":"2026-01-01T00:00:00Z","os":"windows","host":"laptop-7","apps":[],"plugins":[],"marketplaces":[],"skills":[],"agents":[],"mcpServers":[]}`
	if rep, err := Parse(2, json.RawMessage(withHost)); err != nil || rep.Host != "laptop-7" {
		t.Errorf("version 2 carries the host name: %+v %v", rep, err)
	}
	if _, err := Parse(1, json.RawMessage(withHost)); err == nil {
		t.Error("version 1 has no host")
	}
}

func TestVersion(t *testing.T) {
	for header, want := range map[string]int{"": 1, "1": 1, "1, 2": 2, "2,1": 2, "1,2,3": 2, "3": reader.Version, "x": reader.Version} {
		if got := version(header); got != want {
			t.Errorf("version(%q) = %d, want %d", header, got, want)
		}
	}
}

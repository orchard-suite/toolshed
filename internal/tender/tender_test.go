package tender

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/reader"
)

func TestParse(t *testing.T) {
	ok := `{"scannedAt":"2026-01-01T00:00:00Z","os":"darwin","apps":[],"plugins":[],"marketplaces":[],"skills":[],"agents":[],"mcpServers":[]}`
	if _, err := Parse(json.RawMessage(ok)); err != nil {
		t.Fatal(err)
	}
	long := strings.Replace(ok, `"darwin"`, `"`+strings.Repeat("x", MaxString+1)+`"`, 1)
	if _, err := Parse(json.RawMessage(long)); err == nil {
		t.Error("a string over the limit is refused")
	}
	many := make([]reader.Skill, reader.MaxItems+1)
	b, _ := json.Marshal(reader.Report{Skills: many})
	if _, err := Parse(b); err == nil {
		t.Error("a list over the cap is refused")
	}
	if _, err := Parse(json.RawMessage(strings.Replace(ok, `"os"`, `"home":"/x","os"`, 1))); err == nil {
		t.Error("a field version 1 lacks is refused")
	}
}

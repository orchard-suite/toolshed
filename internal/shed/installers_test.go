package shed

import (
	"errors"
	"testing"
)

func TestIntuneNamesEveryIssue(t *testing.T) {
	_, err := Parse([]byte(`version: 1
marketplaces:
  - name: acme
    source: url:plugins.example.com
    address: https://elsewhere.example.com/marketplace.json
tools:
  - {name: orders, kind: cli, source: github.com/acme/orders, version: 1.0.0}
packs:
  - name: laptops
    targets: [laptop]
    tools: [orders]
    rings:
      - {name: canary, groups: [not-a-group]}
      - {name: everyone}
  - name: sandbox
    targets: [sandbox]
    tools: [orders]
    rings:
      - {name: everyone}
installers:
  intune:
    tenant: acme
    prefix: " "
    served: http://served.example.com
    windowsTime: "25:00"
    settings: {extraKnownMarketplaces: {}}
`))
	var inv Invalid
	if !errors.As(err, &inv) {
		t.Fatalf("want Invalid, got %v", err)
	}
	got := map[string]bool{}
	for _, is := range inv {
		got[is.Path] = true
	}
	for _, w := range []string{
		"installers.intune.tenant", "installers.intune.prefix", "installers.intune.served",
		"installers.intune.windowsTime", "installers.intune.settings.extraKnownMarketplaces",
		"marketplaces[0].address", "packs[0].rings[0].groups[0]", "packs[0].rings[1].groups",
	} {
		if !got[w] {
			t.Errorf("no issue at %s in %v", w, inv)
		}
	}
	if len(inv) != 8 {
		t.Errorf("a sandbox pack needs no groups: %v", inv)
	}
}

func TestIntuneDefaults(t *testing.T) {
	in := Intune{}.WithDefaults()
	if in.MacBin != DefaultMacBin || in.WindowsBin != DefaultWindowsBin || in.WindowsTime != DefaultWindowsTime {
		t.Errorf("defaults %+v", in)
	}
}

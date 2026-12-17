package machines

import (
	"context"
	"testing"

	"github.com/orchard-suite/toolshed/internal/ports/shedfile"
	"github.com/orchard-suite/toolshed/internal/shed"
)

const groupShed = `version: 1
tools:
  - {name: claude, kind: cli, source: "url:https://example.com/claude", version: 1.0.0}
packs:
  - name: builders
    targets: [session, laptop]
    tools: [claude]
    rings:
      - name: builders
        groups: [6f1d2c3b-0000-4000-8000-000000000002]
`

func TestAGroupRingNeverHandsASessionToEveryone(t *testing.T) {
	s, err := shed.Parse([]byte(groupShed))
	if err != nil {
		t.Fatal(err)
	}
	m := &Machines{Sheds: shedfile.NewMemory(s)}
	if _, err := m.PacksFor(context.Background(), "someone@example.com", ""); err == nil {
		t.Fatal("with no directory, a session's group ring must be refused, not held by everyone")
	}
	if p, err := m.PacksFor(context.Background(), "someone@example.com", shed.Laptop); err != nil || len(p.Packs) != 1 {
		t.Errorf("a laptop's installer assigns by group, so its packs answer without a directory: %+v %v", p, err)
	}
	m.Members = func(_ context.Context, person string, groups []string) ([]string, error) {
		if person == "lead@example.com" {
			return []string{"6F1D2C3B-0000-4000-8000-000000000002"}, nil
		}
		return nil, nil
	}
	lead, _ := m.PacksFor(context.Background(), "lead@example.com", "")
	other, _ := m.PacksFor(context.Background(), "someone@example.com", "")
	if len(lead.Packs) != 1 || len(other.Packs) != 0 {
		t.Errorf("a member holds the pack and no one else does: lead %+v, other %+v", lead.Packs, other.Packs)
	}
}

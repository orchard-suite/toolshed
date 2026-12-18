package machines

import (
	"context"
	"testing"

	"github.com/orchard-suite/toolshed/internal/shed"
)

func TestRingsReadEachPersonsGroupsOnce(t *testing.T) {
	s, err := shed.Parse([]byte(groupShed))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	m := &Machines{Members: func(context.Context, string, []string) ([]string, error) {
		calls++
		return nil, nil
	}}
	r := m.rings(s, shed.Laptop)
	for _, p := range []string{"a@example.com", "A@example.com", "b@example.com"} {
		if packs, err := r.packs(context.Background(), p); err != nil || len(packs) != 0 {
			t.Errorf("%s holds %+v, %v: a group ring is held by its members only", p, packs, err)
		}
	}
	if calls != 2 {
		t.Errorf("the directory was read %d times for two people", calls)
	}
}

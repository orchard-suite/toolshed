package intune

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"
)

// Graph is the part of Microsoft Graph apply uses: Intune's objects under
// deviceManagement.
type Graph interface {
	List(ctx context.Context, c Collection) ([]Existing, error)
	Create(ctx context.Context, c Collection, body map[string]any) (string, error)
	Update(ctx context.Context, c Collection, id string, body map[string]any) error
	Delete(ctx context.Context, c Collection, id string) error
	Assign(ctx context.Context, c Collection, id string, groups, exclude []string, time string) error
}

// Existing is an object Intune holds.
type Existing struct {
	ID          string
	Name        string
	Description string
}

// Change is one thing apply does, or would do.
type Change struct {
	Action     string     `json:"action"` // create, update, delete, or keep
	Collection Collection `json:"collection"`
	Name       string     `json:"name"`
	ID         string     `json:"id,omitempty"`
	// Groups and Exclude are who the object is assigned to and kept
	// from, for each object apply keeps.
	Groups  []string `json:"groups,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
	object  *Object
}

// Owns says whether Toolshed made an object: its name starts with the
// estate's prefix and a bar. Toolshed never changes any other.
func Owns(prefix, name string) bool { return strings.HasPrefix(name, prefix+" | ") }

var collections = []Collection{Configurations, ShellScripts, HealthScripts}

// Plan says what apply would change for Intune to hold want, and touches
// nothing.
func Plan(ctx context.Context, g Graph, prefix string, want []Object) ([]Change, error) {
	byName := map[string]*Object{}
	for i := range want {
		o := &want[i]
		if !Owns(prefix, o.Name) {
			return nil, fmt.Errorf("%q does not start with the prefix %q", o.Name, prefix+" | ")
		}
		if _, dup := byName[string(o.Collection)+"\x00"+o.Name]; dup {
			return nil, fmt.Errorf("%q is rendered twice", o.Name)
		}
		byName[string(o.Collection)+"\x00"+o.Name] = o
	}
	var out []Change
	seen := map[string]bool{}
	for _, c := range collections {
		have, err := g.List(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", c, err)
		}
		sort.Slice(have, func(i, j int) bool { return have[i].Name < have[j].Name })
		for _, e := range have {
			if !Owns(prefix, e.Name) {
				continue
			}
			key := string(c) + "\x00" + e.Name
			o, wanted := byName[key]
			switch {
			case !wanted || seen[key]:
				out = append(out, Change{Action: "delete", Collection: c, Name: e.Name, ID: e.ID})
			case strings.HasSuffix(e.Description, "toolshed:"+o.Hash()):
				out = append(out, Change{Action: "keep", Collection: c, Name: e.Name, ID: e.ID, Groups: o.Groups, Exclude: o.Exclude})
			default:
				out = append(out, Change{Action: "update", Collection: c, Name: e.Name, ID: e.ID, Groups: o.Groups, Exclude: o.Exclude, object: o})
			}
			seen[key] = true
		}
	}
	for i := range want {
		o := &want[i]
		if !seen[string(o.Collection)+"\x00"+o.Name] {
			out = append(out, Change{Action: "create", Collection: o.Collection, Name: o.Name, Groups: o.Groups, Exclude: o.Exclude, object: o})
		}
	}
	return out, nil
}

// Apply makes Intune hold want: it creates and updates every object first,
// each with its assignments, and deletes what Toolshed owns and no longer
// renders last, so a laptop never goes without its pack between the two.
// It reports each change as it lands, and stops at the first that fails.
func Apply(ctx context.Context, g Graph, prefix string, want []Object, done func(Change)) ([]Change, error) {
	plan, err := Plan(ctx, g, prefix, want)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(plan, func(i, j int) bool { return plan[i].Action != "delete" && plan[j].Action == "delete" })
	for i, ch := range plan {
		switch ch.Action {
		case "create", "update":
			body := maps.Clone(ch.object.Body)
			body["displayName"] = ch.object.Name
			body["description"] = ch.object.Description()
			if ch.Action == "create" {
				if ch.ID, err = g.Create(ctx, ch.Collection, body); err != nil {
					return plan[:i], fmt.Errorf("create %q: %w", ch.Name, err)
				}
			} else {
				if ch.Collection != Configurations {
					delete(body, "@odata.type")
				}
				if err := g.Update(ctx, ch.Collection, ch.ID, body); err != nil {
					return plan[:i], fmt.Errorf("update %q: %w", ch.Name, err)
				}
			}
			if err := g.Assign(ctx, ch.Collection, ch.ID, ch.object.Groups, ch.object.Exclude, ch.object.Time); err != nil {
				return plan[:i], fmt.Errorf("assign %q: %w", ch.Name, err)
			}
		case "delete":
			if err := g.Delete(ctx, ch.Collection, ch.ID); err != nil {
				return plan[:i], fmt.Errorf("delete %q: %w", ch.Name, err)
			}
		}
		plan[i] = ch
		if done != nil {
			done(ch)
		}
	}
	return plan, nil
}

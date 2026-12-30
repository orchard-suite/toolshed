package shed

import (
	"fmt"
	"slices"
)

// How a settings ring's laptops are kept, once Tender may keep them.
const (
	// Beside has Tender keep a laptop's tools while the packs still do:
	// each laptop gets ready, and nothing a person has changes.
	Beside = "beside"
	// Alone has Tender keep them with no pack: Intune keeps only Tender
	// and the settings it starts Claude Code with.
	Alone = "alone"
)

// KeeperTool is the command line that keeps laptops, Tender.
func (s *Shed) KeeperTool() (Tool, error) { return s.Tool(CLI + "/" + s.Installers.Intune.Keeper) }

func (s *Shed) checkKeep(in *Intune) Invalid {
	var out Invalid
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: "installers.intune." + path, Message: fmt.Sprintf(format, a...)})
	}
	modes := []string{}
	for i, r := range in.SettingsRings {
		modes = append(modes, r.Keep)
		if !slices.Contains([]string{"", Beside, Alone}, r.Keep) {
			add(fmt.Sprintf("settingsRings[%d].keep", i), "is beside or alone")
		}
	}
	modes = append(modes, in.Keep)
	if !slices.Contains([]string{"", Beside, Alone}, in.Keep) {
		add("keep", "is beside or alone")
	}
	// A person in two rings gets the first. Were a later one alone and
	// the first not, the packs would leave them and Tender not come.
	for i := 1; i < len(modes); i++ {
		if modes[i] == Alone && modes[i-1] != Alone {
			at := "keep"
			if i < len(in.SettingsRings) {
				at = fmt.Sprintf("settingsRings[%d].keep", i)
			}
			add(at, "is alone only after every ring before it is")
			break
		}
	}
	if !slices.ContainsFunc(modes, func(m string) bool { return m != "" }) {
		return out
	}
	t, err := s.KeeperTool()
	if in.Keeper == "" || err != nil || t.Service == nil || t.Version == "" {
		add("keeper", "names the command line that keeps laptops, an admitted cli with a version and a service")
	}
	return out
}

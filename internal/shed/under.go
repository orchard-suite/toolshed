package shed

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// An entry of the shed (a pack) hands its people everything it names:
// tools, shelf tools, a layer of instructions, a default persona, and
// builders. It may sit under another entry, and whoever holds it holds
// everything it sits under: tools and layers alike, so the two never
// disagree. Where it sits is written by hand, or read from the estate's
// org chart where the entry says so.

// The two words an entry's Under may hold in place of another entry.
const (
	// Organization is the top: the organization's own layer and nothing
	// else is above. Leaving Under out says the same.
	Organization = "organization"
	// Chart is as the org chart has it: the nearest unit above the
	// entry's own that is an entry too.
	Chart = "chart"
)

const noRings = "a pack has at least one ring, or a pack under it"

// Builder is an agent an entry's people may start on work. It holds the
// entry it is declared in and everything that sits above it, and nothing of
// whoever starts it.
type Builder struct {
	// Name is how a person picks it, once in the whole shed.
	Name string `yaml:"name" json:"name"`
	// Template is the runtime's agent template it runs on.
	Template string `yaml:"template" json:"template"`
	// Persona is how it speaks, where that differs from its entry's.
	Persona string `yaml:"persona,omitempty" json:"persona,omitempty"`
}

var layerName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// chartFile is the estate's org chart, a file beside the shed that a
// machine may write: each unit, and the unit it is under.
type chartFile struct {
	Version int             `yaml:"version"`
	Units   map[string]Unit `yaml:"units"`
}

// Unit is one unit of the org chart.
type Unit struct {
	Under string `yaml:"under,omitempty" json:"under,omitempty"`
}

// readChart reads the chart file the shed names. It answers the bytes it
// read.
func (s *Shed) readChart(read func(string) ([]byte, error)) ([]byte, Invalid) {
	issue := func(format string, a ...any) Invalid {
		return Invalid{{Path: "chart", Message: fmt.Sprintf(format, a...)}}
	}
	if s.ChartFile == "" {
		return nil, nil
	}
	if read == nil {
		return nil, issue("a shed with a chart is read from a file, beside its chart file")
	}
	if filepath.Base(s.ChartFile) != s.ChartFile || strings.HasPrefix(s.ChartFile, ".") {
		return nil, issue("names a file beside the shed, by its name alone")
	}
	b, err := read(s.ChartFile)
	if err != nil {
		return nil, issue("%s", err)
	}
	var cf chartFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cf); err != nil {
		return nil, issue("%s: %s", s.ChartFile, err)
	}
	if cf.Version != 1 {
		return nil, issue("%s: version must be 1", s.ChartFile)
	}
	var out Invalid
	for _, name := range sortedKeys(cf.Units) {
		if up := cf.Units[name].Under; up != "" {
			if _, ok := cf.Units[up]; !ok {
				out = append(out, Issue{Path: s.ChartFile + ": " + name, Message: fmt.Sprintf("is under %q, which the chart does not hold", up)})
			}
		}
	}
	s.units = cf.Units
	return b, out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// unit is the org chart's unit an entry stands for: its own name where it
// names none.
func (pk Pack) unit() string { return cmp.Or(pk.Unit, pk.Name) }

// settle works out which entry each entry sits under, refuses what cannot
// be, and hands every entry's people the entries above it.
func (s *Shed) settle() Invalid {
	var out Invalid
	add := func(i int, field, format string, a ...any) {
		out = append(out, Issue{Path: fmt.Sprintf("packs[%d].%s", i, field), Message: fmt.Sprintf(format, a...)})
	}
	at, byUnit := map[string]int{}, map[string]int{}
	for i, pk := range s.Packs {
		at[pk.Name] = i
		if pk.Name == Organization || pk.Name == Chart {
			add(i, "name", "%s is a word under takes, so no pack has it as its name", pk.Name)
		}
		if _, held := s.units[pk.unit()]; !held {
			if pk.Unit != "" {
				add(i, "unit", "%q is not in the chart", pk.Unit)
			}
			continue
		}
		if first, taken := byUnit[pk.unit()]; taken {
			add(i, "unit", "%q is the unit of %s too: one entry stands for a unit", pk.unit(), s.Packs[first].Name)
			continue
		}
		byUnit[pk.unit()] = i
	}
	layers, builders := map[string]string{}, map[string]string{}
	for i := range s.Packs {
		pk := &s.Packs[i]
		pk.Above = ""
		switch pk.Under {
		case "", Organization:
		case Chart:
			above, why := s.charted(pk.unit(), byUnit)
			if why != "" {
				add(i, "under", "%s", why)
			}
			pk.Above = above
		default:
			if _, ok := at[pk.Under]; !ok {
				add(i, "under", "%q is not a pack here: name one, or %s, or %s", pk.Under, Organization, Chart)
				continue
			}
			pk.Above = pk.Under
		}
		if pk.Person != "" && (pk.Under != "" || pk.Layer != "" || pk.Persona != "" || len(pk.Builders) > 0) {
			add(i, "person", "a person's own pack holds their tools alone: it sits under nothing, and has no layer, persona, or builders")
		}
		if above, ok := at[pk.Above]; ok && s.Packs[above].Person != "" {
			add(i, "under", "%s is one person's own pack, so nothing sits under it", pk.Above)
		}
		if pk.Layer != "" {
			if !layerName.MatchString(pk.Layer) {
				add(i, "layer", "is lowercase words joined by hyphens: the text at instructions/domain/<layer> on the hub")
			}
			if other, taken := layers[pk.Layer]; taken {
				add(i, "layer", "%q is %s's layer: a layer belongs to one pack, and whoever should read it holds that pack or one under it", pk.Layer, other)
			}
			layers[pk.Layer] = pk.Name
		}
		for j, b := range pk.Builders {
			f := fmt.Sprintf("builders[%d]", j)
			if !layerName.MatchString(b.Name) {
				add(i, f+".name", "is lowercase words joined by hyphens")
			}
			if other, taken := builders[b.Name]; taken {
				add(i, f+".name", "%q is a builder of %s already: a person picks a builder by its name alone", b.Name, other)
			}
			builders[b.Name] = pk.Name
			if b.Template == "" {
				add(i, f+".template", "names the runtime's agent template it runs on")
			}
		}
	}
	for i, pk := range s.Packs {
		if loop := s.loop(pk.Name, at); loop != "" {
			add(i, "under", "goes round: %s", loop)
		}
	}
	if len(out) > 0 {
		return out
	}
	for i := range s.Packs {
		s.Packs[i].depth = len(s.above(s.Packs[i].Name))
	}
	s.reach()
	for i, pk := range s.Packs {
		if len(pk.Rings) == 0 {
			add(i, "rings", noRings)
		}
		for _, r := range pk.Rings {
			// The installer can only hand a laptop pack to a group, so one
			// that comes from below by a person's name would miss them.
			if r.Through != "" && len(r.Groups) == 0 && s.Installers.Intune != nil && slices.Contains(pk.Targets, Laptop) {
				add(i, "rings", "%s is under it, and its ring %s names no groups: the Intune groups that hold the ring's laptops", r.Through, r.Name)
			}
		}
	}
	return out
}

// charted is the entry nearest above unit in the org chart, empty where
// none is, or why the chart cannot say.
func (s *Shed) charted(unit string, byUnit map[string]int) (above, why string) {
	if len(s.units) == 0 {
		return "", "the shed names no chart, so nothing says what is above it: add chart, or name the pack it sits under"
	}
	u, ok := s.units[unit]
	if !ok {
		return "", fmt.Sprintf("%q is not in the chart: name its unit, or the pack it sits under", unit)
	}
	seen := map[string]bool{unit: true}
	for u.Under != "" {
		if seen[u.Under] {
			return "", fmt.Sprintf("the chart goes round at %q", u.Under)
		}
		seen[u.Under] = true
		if i, held := byUnit[u.Under]; held {
			return s.Packs[i].Name, ""
		}
		u = s.units[u.Under]
	}
	return "", ""
}

// loop says how an entry comes round to itself; empty where it does not.
func (s *Shed) loop(name string, at map[string]int) string {
	path := []string{name}
	for up := s.Packs[at[name]].Above; up != ""; up = s.Packs[at[up]].Above {
		path = append(path, up)
		if up == name {
			return strings.Join(path, " under ")
		}
		if len(path) > len(s.Packs) {
			return "" // It meets a loop it is not in, which that loop's own entries say.
		}
	}
	return ""
}

// above is every entry name sits under, broadest first.
func (s *Shed) above(name string) []string {
	var out []string
	for pk, ok := s.Pack(name); ok && pk.Above != ""; pk, ok = s.Pack(pk.Above) {
		out = append(out, pk.Above)
	}
	slices.Reverse(out)
	return out
}

// reach gives every entry the rings of each entry under it, so whoever
// holds one holds all it sits under. Every answer about who holds a pack
// (a person's, a laptop's installer, a second yes) reads the rings, so none
// can leave an entry above out.
func (s *Shed) reach() {
	own := make([][]Ring, len(s.Packs))
	for i, pk := range s.Packs {
		own[i] = pk.Rings
	}
	for i := range s.Packs {
		rings := slices.Clone(own[i])
		for j, below := range s.Packs {
			if !slices.Contains(s.above(below.Name), s.Packs[i].Name) {
				continue
			}
			for _, r := range own[j] {
				r.Through = below.Name
				rings = append(rings, r)
			}
		}
		s.Packs[i].Rings = rings
	}
}

// order sorts names of packs as a person reads them: broadest first, and
// in the shed's own order beside each other. What one person was given
// comes last.
func (s *Shed) order(list []Assigned) []Assigned {
	rank := func(a Assigned) int {
		pk, _ := s.Pack(a.Pack)
		if pk.Person != "" || pk.Given {
			return len(s.Packs) + 1
		}
		return pk.depth
	}
	slices.SortStableFunc(list, func(a, b Assigned) int { return cmp.Compare(rank(a), rank(b)) })
	return list
}

// Entry is a pack someone holds, wherever they work, and what it hands
// them beside its tools.
type Entry struct {
	Assigned
	// Above is the entry it sits under; empty is the organization.
	Above   string `json:"above,omitempty"`
	Layer   string `json:"layer,omitempty"`
	Persona string `json:"persona,omitempty"`
}

// Handed is everything one person or one builder is handed, worked out
// once: the entries they hold, broadest first and each once, and from those
// same entries their layers and their default persona.
type Handed struct {
	Entries []Entry `json:"entries"`
	// Layers are the entries' layers, in the order they are read. Null where
	// no entry of the shed names one yet, so an estate that moves over keeps
	// the layers its hub hands out by pack name until its shed says.
	Layers []string `json:"layers"`
	// Persona is the nearest entry's that names one; empty leaves it to the
	// organization.
	Persona string `json:"persona,omitempty"`
}

func (s *Shed) handed(list []Assigned) Handed {
	h := Handed{Entries: []Entry{}}
	if s.Layered() {
		h.Layers = []string{}
	}
	for _, a := range list {
		pk, _ := s.Pack(a.Pack)
		h.Entries = append(h.Entries, Entry{Assigned: a, Above: pk.Above, Layer: pk.Layer, Persona: pk.Persona})
		if pk.Layer != "" {
			h.Layers = append(h.Layers, pk.Layer)
		}
		h.Persona = cmp.Or(pk.Persona, h.Persona)
	}
	return h
}

// Layered is whether the shed says who reads which layer: some entry names
// one.
func (s *Shed) Layered() bool {
	return slices.ContainsFunc(s.Packs, func(pk Pack) bool { return pk.Layer != "" })
}

// HandedTo is what person is handed, whatever machine they work on. member
// is as For takes it, and is read: a layer is never guessed.
func (s *Shed) HandedTo(person string, member map[string]bool) Handed {
	return s.handed(s.held(func(Pack) bool { return true }, person, member))
}

// Declared is a builder and the entry it is declared in.
type Declared struct {
	Builder
	Entry string `json:"entry"`
}

// Line is one entry of the shed as an outline has it: where it sits, and
// what it hands out beside its tools, whoever holds it.
type Line struct {
	Name string `json:"name"`
	// Title is what people read for it, where the shed says one.
	Title string `json:"title,omitempty"`
	// Unit is the org chart's unit it stands for.
	Unit string `json:"unit"`
	// Above is every entry it sits under, broadest first.
	Above []string `json:"above"`
	Layer string   `json:"layer,omitempty"`
	// Persona is the nearest one named, its own or an entry's above it.
	Persona  string    `json:"persona,omitempty"`
	Builders []Builder `json:"builders"`
}

// Outline is every entry of the shed but one person's own, in its order.
// The hub reads it to say what a role or a builder is handed, and which
// builder is nearest to a department's work.
func (s *Shed) Outline() []Line {
	out := []Line{}
	for _, pk := range s.Packs {
		if pk.Person != "" {
			continue
		}
		l := Line{Name: pk.Name, Title: pk.Title, Unit: pk.unit(), Above: append([]string{}, s.above(pk.Name)...), Layer: pk.Layer, Persona: s.handed(s.chain(pk.Name)).Persona, Builders: []Builder{}}
		for _, b := range pk.Builders {
			b.Persona = cmp.Or(b.Persona, l.Persona)
			l.Builders = append(l.Builders, b)
		}
		out = append(out, l)
	}
	return out
}

// Builder finds a builder by its name, with the persona it speaks in.
func (s *Shed) Builder(name string) (Declared, bool) {
	for _, l := range s.Outline() {
		for _, b := range l.Builders {
			if b.Name == name {
				return Declared{Builder: b, Entry: l.Name}, true
			}
		}
	}
	return Declared{}, false
}

// BuilderRing is the ring a builder holds its entries by.
const BuilderRing = "builder"

// chain is an entry and everything it sits under, broadest first.
func (s *Shed) chain(entry string) []Assigned {
	var out []Assigned
	for _, name := range append(s.above(entry), entry) {
		out = append(out, Assigned{Pack: name, Ring: BuilderRing})
	}
	return out
}

// HandedToBuilder is what a builder is handed: its entry's and everything
// above it, and nothing of whoever starts it.
func (s *Shed) HandedToBuilder(b Declared) Handed {
	h := s.handed(s.chain(b.Entry))
	h.Persona = b.Persona
	return h
}

// HoldsBuilder is every pack of a builder's entries on target, as Holds is
// a person's.
func (s *Shed) HoldsBuilder(b Declared, target string) []Holding {
	out := []Holding{}
	for _, a := range s.chain(b.Entry) {
		if pk, _ := s.Pack(a.Pack); slices.Contains(pk.Targets, target) {
			out = append(out, s.hold(a, nil, nil))
		}
	}
	return out
}

// Known is what the hub holds that the shed may name: the layers that say
// something, the personas in use, the agent templates its runtime runs, and
// the units of the org chart as it reads them.
type Known struct {
	Layers    []string        `json:"layers"`
	Personas  []string        `json:"personas"`
	Templates []string        `json:"templates"`
	Units     map[string]Unit `json:"units"`
}

// ChartYAML is the hub's org chart as the chart file a shed names, so a
// machine can keep that file and a person reads each change to it.
func (k Known) ChartYAML() ([]byte, error) {
	if len(k.Units) == 0 {
		return nil, errors.New("the hub reads no org chart")
	}
	return yaml.Marshal(chartFile{Version: 1, Units: k.Units})
}

// Unknown names everything the shed hands out that the hub does not hold.
func (s *Shed) Unknown(k Known) Invalid {
	var out Invalid
	want := func(path, name string, have []string, format string) {
		if name != "" && !slices.Contains(have, name) {
			out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, name)})
		}
	}
	const persona = "the hub has no persona %q in use"
	for i, pk := range s.reviewed {
		p := fmt.Sprintf("packs[%d]", i)
		want(p+".layer", pk.Layer, k.Layers, "the hub holds no text for the layer %q: an admin writes it at instructions/domain/<layer> first")
		want(p+".persona", pk.Persona, k.Personas, persona)
		for j, b := range pk.Builders {
			f := fmt.Sprintf("%s.builders[%d]", p, j)
			want(f+".persona", b.Persona, k.Personas, persona)
			want(f+".template", b.Template, k.Templates, "the runtime runs no agent template %q")
		}
	}
	return out
}

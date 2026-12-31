package shed

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Installers is what renderers need to hand packs to the estate's own
// installers. Every value is the estate's.
type Installers struct {
	Intune *Intune `yaml:"intune,omitempty" json:"intune,omitempty"`
}

// Intune is what `toolshed intune` needs to keep Intune holding every
// laptop pack.
type Intune struct {
	// Tenant is the Entra tenant id Intune lives in.
	Tenant string `yaml:"tenant" json:"tenant"`
	// Prefix starts the name of every object Toolshed owns in Intune.
	// Apply changes and deletes only objects whose names start with it.
	Prefix string `yaml:"prefix" json:"prefix"`
	// Publisher is shown on each Windows remediation.
	Publisher string `yaml:"publisher" json:"publisher"`
	// Served is the https address tools are served from, one folder per
	// version: <served>/<name>/<version>/ holds SHA256SUMS and the files.
	Served string `yaml:"served" json:"served"`
	// Settings are Claude Code managed settings every laptop pack's
	// machines get, beside the marketplaces the shed names.
	Settings map[string]any `yaml:"settings,omitempty" json:"settings,omitempty"`
	// MacSettings and WindowsSettings are layered onto Settings on one
	// system alone, for a value that differs by system, such as a path.
	MacSettings     map[string]any `yaml:"macSettings,omitempty" json:"macSettings,omitempty"`
	WindowsSettings map[string]any `yaml:"windowsSettings,omitempty" json:"windowsSettings,omitempty"`
	// SettingsRings give the people in their groups more managed
	// settings than everyone gets, the first ring that lists a person
	// winning.
	SettingsRings []SettingsRing `yaml:"settingsRings,omitempty" json:"settingsRings,omitempty"`
	// Keeper is the command line that keeps laptops' tools, Tender, where
	// Keep or a settings ring has it do so.
	Keeper string `yaml:"keeper,omitempty" json:"keeper,omitempty"`
	// Keep is how the laptops of everyone no settings ring lists get
	// their tools: empty from the packs, beside, or alone.
	Keep string `yaml:"keep,omitempty" json:"keep,omitempty"`
	// MacBin is where command lines land on a Mac.
	MacBin string `yaml:"macBin,omitempty" json:"macBin,omitempty"`
	// WindowsBin is where command lines land on Windows; it is put on
	// the machine's PATH.
	WindowsBin string `yaml:"windowsBin,omitempty" json:"windowsBin,omitempty"`
	// WindowsTime is when each day Windows runs the remediations, HH:MM
	// local.
	WindowsTime string `yaml:"windowsTime,omitempty" json:"windowsTime,omitempty"`
}

// Defaults for the folders and the time an estate leaves out.
const (
	DefaultMacBin      = "/usr/local/bin"
	DefaultWindowsBin  = `C:\Program Files\Toolshed\bin`
	DefaultWindowsTime = "09:00"
)

// WithDefaults fills the values an estate left out.
func (i Intune) WithDefaults() Intune {
	if i.MacBin == "" {
		i.MacBin = DefaultMacBin
	}
	if i.WindowsBin == "" {
		i.WindowsBin = DefaultWindowsBin
	}
	if i.WindowsTime == "" {
		i.WindowsTime = DefaultWindowsTime
	}
	return i
}

var (
	guid    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hhmm    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	ownKeys = []string{"extraKnownMarketplaces", "policyHelper"}
)

func (s *Shed) checkInstallers() Invalid {
	in := s.Installers.Intune
	if in == nil {
		return nil
	}
	var out Invalid
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	p := "installers.intune"
	if !guid.MatchString(in.Tenant) {
		add(p+".tenant", "must be the tenant's id")
	}
	if strings.TrimSpace(in.Prefix) == "" {
		add(p+".prefix", "is required: every object Toolshed owns starts with it")
	}
	if u, err := url.Parse(in.Served); err != nil || u.Scheme != "https" || u.Host == "" {
		add(p+".served", "must be an https address")
	}
	if in.WindowsTime != "" && !hhmm.MatchString(in.WindowsTime) {
		add(p+".windowsTime", "must be HH:MM")
	}
	out = append(out, checkSettings(p+".settings", in.Settings)...)
	out = append(out, checkSettings(p+".macSettings", in.MacSettings)...)
	out = append(out, checkSettings(p+".windowsSettings", in.WindowsSettings)...)
	out = append(out, checkSettingsRings(p, in.SettingsRings)...)
	out = append(out, s.checkKeep(in)...)
	for i, m := range s.Marketplaces {
		if strings.HasPrefix(m.Source, "github:") {
			continue
		}
		_, rest, _ := strings.Cut(m.Source, ":")
		host, _, _ := strings.Cut(rest, "/")
		u, err := url.Parse(m.Address)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, host) {
			add(fmt.Sprintf("marketplaces[%d].address", i), "must be the https address on the source's host, for Intune")
		}
	}
	for i, pk := range s.Packs {
		if !slices.Contains(pk.Targets, Laptop) {
			continue
		}
		for j, r := range pk.Rings {
			if len(r.Groups) == 0 {
				add(fmt.Sprintf("packs[%d].rings[%d].groups", i, j), "is required: the Intune groups that hold the ring's laptops")
			}
		}
	}
	return out
}

// Package app is wiring only: the settings, the kit, the modules, and the
// door.
package app

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Settings are every setting Toolshed reads, checked when it starts.
type Settings struct {
	PublicURL    string
	LogLevel     string
	DatabaseURL  string
	DatabaseAuth string
	// Directory is where rings' groups are read: empty for none, or
	// entra, as the pod's workload identity.
	Directory string
	ShedFile  string
	// Ask is where a change that needs a second yes is asked for: an
	// Orrery's machine port, the origin people open it at, the action to
	// run, and the token to ask with. Empty refuses such a change.
	Ask       string
	AskWeb    string
	AskAction string
	AskToken  string
	Tokens    string
	// List is the estate's signed list in its registry,
	// <registry>/<repository>:<tag>. With one, a machine's Tender keeps
	// its person's tools; empty, machines only report.
	List         string
	DeviceCAFile string
	DeviceIDFrom string
	DevicePerson string
	ReportEvery  time.Duration
	Addr         string
	// AddressHeader is the header the proxy in front writes a caller's
	// address to. Empty takes the connection's own.
	AddressHeader string
}

// Load reads the settings from getenv, naming every bad one at once. A
// secret also takes <NAME>_FILE.
func Load(getenv func(string) string) (Settings, error) {
	var errs []error
	secret := func(name string) string {
		if path := getenv(name + "_FILE"); path != "" {
			b, err := os.ReadFile(path)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s_FILE: %w", name, err))
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		return getenv(name)
	}
	s := Settings{
		PublicURL:     strings.TrimSuffix(getenv("PUBLIC_URL"), "/"),
		LogLevel:      getenv("LOG_LEVEL"),
		DatabaseURL:   secret("DATABASE_URL"),
		DatabaseAuth:  getenv("DATABASE_AUTH"),
		Directory:     getenv("TOOLSHED_DIRECTORY"),
		ShedFile:      getenv("TOOLSHED_SHED_FILE"),
		Ask:           strings.TrimSuffix(getenv("TOOLSHED_ASK_URL"), "/"),
		AskWeb:        strings.TrimSuffix(getenv("TOOLSHED_ASK_WEB"), "/"),
		AskAction:     getenv("TOOLSHED_ASK_ACTION"),
		AskToken:      secret("TOOLSHED_ASK_TOKEN"),
		Tokens:        secret("TOOLSHED_TOKENS"),
		List:          getenv("TOOLSHED_LIST"),
		DeviceCAFile:  getenv("DEVICE_CA_FILE"),
		DeviceIDFrom:  getenv("DEVICE_ID_FROM"),
		DevicePerson:  getenv("DEVICE_PERSON_FROM"),
		ReportEvery:   time.Hour,
		Addr:          getenv("TOOLSHED_ADDR"),
		AddressHeader: getenv("CLIENT_ADDRESS_HEADER"),
	}
	if s.Addr == "" {
		s.Addr = ":8081"
	}
	if s.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL: required, the address of Toolshed's own Postgres database"))
	}
	switch s.DatabaseAuth {
	case "", "password", "azure":
	default:
		errs = append(errs, fmt.Errorf("DATABASE_AUTH %q: want password or azure", s.DatabaseAuth))
	}
	switch s.Directory {
	case "", "entra":
	default:
		errs = append(errs, fmt.Errorf("TOOLSHED_DIRECTORY %q: want entra, or leave it unset", s.Directory))
	}
	if s.Ask != "" && (s.AskWeb == "" || s.AskAction == "" || s.AskToken == "") {
		errs = append(errs, errors.New("TOOLSHED_ASK_URL: TOOLSHED_ASK_WEB, TOOLSHED_ASK_ACTION, and TOOLSHED_ASK_TOKEN are required beside it"))
	}
	if s.PublicURL != "" {
		if u, err := url.Parse(s.PublicURL); err != nil || u.Scheme == "" || u.Host == "" || (u.Path != "" && u.Path != "/") {
			errs = append(errs, fmt.Errorf("PUBLIC_URL %q: want scheme and host, such as https://toolshed.example.com", s.PublicURL))
		}
	}
	if s.DeviceCAFile != "" && s.PublicURL == "" {
		errs = append(errs, errors.New("DEVICE_CA_FILE: the device door checks each post's audience against PUBLIC_URL; set it too"))
	}
	if s.List != "" && s.DeviceCAFile == "" {
		errs = append(errs, errors.New("TOOLSHED_LIST: machines ask for it at the device door; set DEVICE_CA_FILE too"))
	}
	if v := getenv("TOOLSHED_REPORT_EVERY_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 {
			errs = append(errs, fmt.Errorf("TOOLSHED_REPORT_EVERY_MINUTES %q: want a number of minutes, 5 or more", v))
		}
		s.ReportEvery = time.Duration(n) * time.Minute
	}
	return s, errors.Join(errs...)
}

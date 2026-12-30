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
	// Repo is the repository the shed file is reviewed in, RepoBranch and
	// RepoPath where it is there, and the rest how Toolshed signs in to
	// give and take tools in it. Empty is a Toolshed that only reads.
	Repo                string
	RepoBranch          string
	RepoPath            string
	RepoToken           string
	RepoApp             string
	RepoAppInstallation string
	RepoAppKey          string
	Tokens              string
	DeviceCAFile        string
	DeviceIDFrom        string
	DevicePerson        string
	ReportEvery         time.Duration
	Addr                string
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
		PublicURL:           strings.TrimSuffix(getenv("PUBLIC_URL"), "/"),
		LogLevel:            getenv("LOG_LEVEL"),
		DatabaseURL:         secret("DATABASE_URL"),
		DatabaseAuth:        getenv("DATABASE_AUTH"),
		Directory:           getenv("TOOLSHED_DIRECTORY"),
		ShedFile:            getenv("TOOLSHED_SHED_FILE"),
		Repo:                getenv("TOOLSHED_REPO"),
		RepoBranch:          getenv("TOOLSHED_REPO_BRANCH"),
		RepoPath:            getenv("TOOLSHED_REPO_PATH"),
		RepoToken:           secret("TOOLSHED_REPO_TOKEN"),
		RepoApp:             getenv("TOOLSHED_REPO_APP_ID"),
		RepoAppInstallation: getenv("TOOLSHED_REPO_APP_INSTALLATION"),
		RepoAppKey:          secret("TOOLSHED_REPO_APP_KEY"),
		Tokens:              secret("TOOLSHED_TOKENS"),
		DeviceCAFile:        getenv("DEVICE_CA_FILE"),
		DeviceIDFrom:        getenv("DEVICE_ID_FROM"),
		DevicePerson:        getenv("DEVICE_PERSON_FROM"),
		ReportEvery:         time.Hour,
		Addr:                getenv("TOOLSHED_ADDR"),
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
	if s.Repo != "" && s.RepoPath == "" {
		errs = append(errs, errors.New("TOOLSHED_REPO_PATH: required beside TOOLSHED_REPO, the grants file's path in it"))
	}
	if s.PublicURL != "" {
		if u, err := url.Parse(s.PublicURL); err != nil || u.Scheme == "" || u.Host == "" || (u.Path != "" && u.Path != "/") {
			errs = append(errs, fmt.Errorf("PUBLIC_URL %q: want scheme and host, such as https://toolshed.example.com", s.PublicURL))
		}
	}
	if s.DeviceCAFile != "" && s.PublicURL == "" {
		errs = append(errs, errors.New("DEVICE_CA_FILE: the device door checks each post's audience against PUBLIC_URL; set it too"))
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

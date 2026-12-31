package app

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orchard-suite/platformkit/v3/device"
	"github.com/orchard-suite/platformkit/v3/guard"
	"github.com/orchard-suite/platformkit/v3/telemetry"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/azure"
	"github.com/orchard-suite/toolshed/internal/gate"
	"github.com/orchard-suite/toolshed/internal/machines"
	"github.com/orchard-suite/toolshed/internal/obs"
	"github.com/orchard-suite/toolshed/internal/ports/entra"
	"github.com/orchard-suite/toolshed/internal/ports/orrery"
	"github.com/orchard-suite/toolshed/internal/ports/registry"
	"github.com/orchard-suite/toolshed/internal/ports/shedfile"
	"github.com/orchard-suite/toolshed/internal/tender"
)

// App is Toolshed, wired.
type App struct {
	Settings Settings
	Version  string
	Log      *slog.Logger
	Store    *machines.Store
	Machines *machines.Machines
	Metrics  *obs.Metrics
	Gate     *gate.Gate
	Devices  *device.Door
	// Lists is the estate's signed list; nil when it has none.
	Lists    tender.Lists
	draining atomic.Bool
}

// OpenStore opens the database the settings name.
func OpenStore(s Settings) (*machines.Store, error) {
	opts := machines.Options{URL: s.DatabaseURL}
	if s.DatabaseAuth == "azure" {
		id, err := azure.FromEnv()
		if err != nil {
			return nil, fmt.Errorf("DATABASE_AUTH=azure: %w", err)
		}
		opts.Password = azure.Tokens(id, azure.PostgresAudience)
	}
	return machines.Open(opts)
}

// New wires every module from settings. The store must be migrated.
func New(s Settings, version string, log *slog.Logger, store *machines.Store) (*App, error) {
	metrics, err := obs.New()
	if err != nil {
		return nil, err
	}
	a := &App{Settings: s, Version: version, Log: log, Store: store, Metrics: metrics}
	var sheds machines.Sheds
	if s.ShedFile == "" {
		log.Info("shed.empty", "component", "shed", "reason", "TOOLSHED_SHED_FILE is not set, so nothing is admitted")
		sheds = shedfile.NewMemory(nil)
	} else {
		f, err := shedfile.Open(s.ShedFile, 30*time.Second, log)
		if err != nil {
			return nil, fmt.Errorf("TOOLSHED_SHED_FILE: %w", err)
		}
		f.Rejected = metrics.ShedRejected
		sheds = f
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	granted, err := machines.OpenGranted(ctx, sheds, store, log)
	if err != nil {
		return nil, fmt.Errorf("read what was given and taken: %w", err)
	}
	a.Machines = &machines.Machines{Store: store, Sheds: granted, Log: log}
	if s.Directory == "entra" {
		id, err := azure.FromEnv()
		if err != nil {
			return nil, fmt.Errorf("TOOLSHED_DIRECTORY=entra: %w", err)
		}
		a.Machines.Members = entra.Directory{Token: azure.Tokens(id, entra.Audience)}.Members
	}
	if s.Ask != "" {
		a.Machines.Asker = orrery.Approvals{URL: s.Ask, Web: s.AskWeb, Action: s.AskAction, Token: s.AskToken}
	} else {
		log.Info("asks.off", "component", "machines", "reason", "TOOLSHED_ASK_URL is not set, so a change that needs a second yes is refused")
	}
	tokens, err := gate.Parse(s.Tokens)
	if err != nil {
		return nil, fmt.Errorf("TOOLSHED_TOKENS: %w", err)
	}
	if len(tokens) == 0 {
		log.Warn("gate.closed", "component", "gate", "reason", "TOOLSHED_TOKENS holds no token, so no reader can sign in")
	}
	a.Gate = gate.New(tokens)
	if s.DeviceCAFile != "" {
		pem, err := os.ReadFile(s.DeviceCAFile)
		if err != nil {
			return nil, fmt.Errorf("DEVICE_CA_FILE: %w", err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("DEVICE_CA_FILE: holds no PEM certificate")
		}
		if a.Devices, err = device.New(device.Config{Audience: s.PublicURL, Roots: roots, DeviceFrom: s.DeviceIDFrom, PersonFrom: s.DevicePerson}, log); err != nil {
			return nil, fmt.Errorf("device door: %w", err)
		}
	} else {
		log.Info("tender.off", "component", "tender", "reason", "DEVICE_CA_FILE is not set, so no machine can report")
	}
	if s.List != "" {
		if a.Lists, err = registry.Open(ctx, s.List, time.Minute, log); err != nil {
			return nil, fmt.Errorf("TOOLSHED_LIST: %w", err)
		}
	} else {
		log.Info("list.off", "component", "list", "reason", "TOOLSHED_LIST is not set, so Tender keeps no machine's tools")
	}
	return a, nil
}

// Routes are every route on the machine door.
func (a *App) Routes() []api.Route {
	routes := a.Machines.Routes(a.Gate)
	if a.Devices != nil {
		h := a.Devices.Wrap(tender.Handler(tender.Options{Store: a.Store, Sheds: a.Machines.Sheds, Every: a.Settings.ReportEvery, Seen: a.Metrics.Report, Log: a.Log}))
		routes = append(routes,
			api.Route{Method: "GET", Path: tender.Path, Role: "device", Summary: "A device asks whether Toolshed takes its agent-tooling report, and how often", Answer: "accept, version (the newest the device lists in Tender-Versions, else 1), every, and look: the command lines and apps to look for", Handler: h},
			api.Route{Method: "POST", Path: tender.Path, Role: "device", Summary: "A device posts its agent-tooling report, which replaces its last", Answer: "Kept", Handler: h},
		)
		if a.Lists != nil {
			k := tender.Keep{Lists: a.Lists, Held: a.Machines.HeldOnLaptop, Kept: a.Store.Kept, Log: a.Log}
			routes = append(routes,
				api.Route{Method: "GET", Path: tender.ToolsPath, Role: "device", Summary: "A device asks which tools its person holds; If-None-Match with the last ETag answers 304 when nothing changed", Answer: "person, list (the estate's signed list, base64), signature (base64), and held: the ids of the tools the person holds", Handler: a.Devices.Wrap(http.HandlerFunc(k.Tools))},
				api.Route{Method: "GET", Path: tender.FilesPath, Role: "device", Summary: "A device gets a file of a tool its person holds, by its sha256", Answer: "The file's bytes", Handler: a.Devices.Wrap(http.HandlerFunc(k.File))},
			)
		}
	}
	routes = append(routes,
		api.Route{Method: "POST", Path: "/mcp", Role: gate.Viewer, Summary: "The agent tools, over MCP's streamable HTTP", Answer: "An MCP answer", Handler: a.Gate.Need(gate.Viewer, a.mcp())},
		api.Route{Method: "GET", Path: "/healthz", Summary: "The process runs", Answer: "ok and version", Handler: http.HandlerFunc(a.healthz)},
		api.Route{Method: "GET", Path: "/readyz", Summary: "Toolshed can serve", Answer: "ok", Handler: http.HandlerFunc(a.readyz)},
	)
	return routes
}

// Definition is the API's OpenAPI document.
func (a *App) Definition() map[string]any {
	routes := a.Routes()
	routes = append(routes, api.Route{Method: "GET", Path: "/v1/openapi.json", Summary: "This definition", Answer: "OpenAPI 3.1"})
	return api.OpenAPI("Toolshed", a.Version, routes)
}

// public is every route open to a caller nobody knows.
var public = []guard.Door{
	{Pattern: "GET /healthz", Why: "the cluster asks whether the process runs, and it says no more"},
	{Pattern: "GET /readyz", Why: "the cluster asks whether it can serve, and it says no more"},
	{Pattern: "GET /v1/openapi.json", Why: "the API's definition, which the public repository holds too"},
}

// Port is the machine door: every route shut but the public ones.
func (a *App) Port() (*guard.Port, error) {
	mux := guard.NewMux()
	api.Mount(mux, a.Routes())
	def, _ := json.Marshal(a.Definition())
	mux.HandleFunc("GET /v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(def)
	})
	mux.Handle("/", a.Gate.Known(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.Fail(w, r, http.StatusNotFound, api.NotFound, "No route "+r.Method+" "+r.URL.Path+"; GET /v1/openapi.json lists them.", nil)
	})))
	return guard.New(mux, guard.Config{Service: "toolshed", Kind: guard.Machines, Public: public, AddressHeader: a.Settings.AddressHeader, Refuse: func(w http.ResponseWriter, r *http.Request, _ int, _ string) { gate.SignIn(w, r) }}, a.Log)
}

// Handler is the machine door, as it is served.
func (a *App) Handler() (http.Handler, error) {
	port, err := a.Port()
	if err != nil {
		return nil, err
	}
	return telemetry.Handler(api.Serve(port, "machine", a.Log), "machine"), nil
}

func (a *App) mcp() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "toolshed", Version: a.Version}, &mcp.ServerOptions{Instructions: machines.Instructions})
	a.Machines.Tools(server, a.Metrics.Tool)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func (a *App) healthz(w http.ResponseWriter, _ *http.Request) {
	api.JSON(w, http.StatusOK, map[string]any{"ok": true, "version": a.Version})
}

func (a *App) readyz(w http.ResponseWriter, r *http.Request) {
	if a.draining.Load() {
		w.Header().Set("Retry-After", "5")
		api.Fail(w, r, http.StatusServiceUnavailable, api.Unavailable, "Toolshed is stopping.", map[string]any{"retryAfter": 5})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.Store.Ping(ctx); err != nil {
		w.Header().Set("Retry-After", "5")
		api.Fail(w, r, http.StatusServiceUnavailable, api.Unavailable, "Toolshed cannot reach its database.", map[string]any{"retryAfter": 5})
		return
	}
	api.JSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Serve runs the machine door until ctx ends, then drains: readyz turns
// 503, open requests finish, and it returns.
func (a *App) Serve(ctx context.Context) error {
	h, err := a.Handler()
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: a.Settings.Addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute}
	watch, stop := context.WithCancel(ctx)
	defer stop()
	go a.Machines.Watch(watch)
	if l, ok := a.Lists.(interface{ Watch(context.Context) }); ok {
		go l.Watch(watch)
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	a.Log.Info("serve.started", "component", "app", "addr", a.Settings.Addr, "tender", a.Devices != nil)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	a.draining.Store(true)
	a.Log.Info("serve.draining", "component", "app")
	time.Sleep(drainWait)
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdown)
	a.Log.Info("serve.stopped", "component", "app")
	return err
}

// drainWait is how long readyz answers 503 before the server stops
// taking requests, so the cluster stops sending them first.
var drainWait = 5 * time.Second

// Package tender is Toolshed's side of Tender, the suite's device agent:
// the two calls a device makes to the toolshed reader's address, behind
// platformkit's device door. A device asks what Toolshed takes, then
// posts its report; each post replaces the machine's last one whole.
package tender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orchard-suite/platformkit/v3/device"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/machines"
	"github.com/orchard-suite/toolshed/internal/shed"
	"github.com/orchard-suite/toolshed/reader"
)

// Path is the address Tender reaches the toolshed reader at.
const Path = "/tender/v1/readers/" + reader.Name

// MaxString is the longest string a report may hold; Tender holds every
// reader to it.
const MaxString = reader.MaxString

// MaxBody is the largest report Toolshed takes.
const MaxBody = 4 << 20

// VersionsHeader is the header a device's ask lists the report versions
// it can write in, as numbers with commas between. An ask without it is
// from a Tender that writes only version 1.
const VersionsHeader = "Tender-Versions"

// Options are what the routes need.
type Options struct {
	Store *machines.Store
	// Sheds is the shed the ask names its command lines from.
	Sheds machines.Sheds
	// Every is how often a device is asked to report.
	Every time.Duration
	// Seen is told each report's outcome.
	Seen func(ctx context.Context, outcome string)
	Log  *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Handler answers the ask and takes the post. It expects the device door
// in front of it: a request with no device in its context is refused.
func Handler(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Seen == nil {
		o.Seen = func(context.Context, string) {}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dev, ok := device.From(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusUnauthorized, api.SignIn, "A device signs its request with its certificate's key.", nil)
			return
		}
		api.SetCaller(r.Context(), api.Caller{Kind: "device", Name: dev.ID})
		switch r.Method {
		case http.MethodGet:
			api.JSON(w, http.StatusOK, map[string]any{"accept": true, "version": version(r.Header.Get(VersionsHeader)), "every": every(o.Every), "look": look(o.Sheds.Current())})
		case http.MethodPost:
			take(w, r, dev, o)
		}
	})
}

// envelope is what Tender posts around a reader's report.
type envelope struct {
	Reader  string          `json:"reader"`
	Version int             `json:"version"`
	At      time.Time       `json:"at"`
	Report  json.RawMessage `json:"report"`
}

func take(w http.ResponseWriter, r *http.Request, dev device.Device, o Options) {
	ctx := r.Context()
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if err != nil {
		refuse(w, r, o, dev, http.StatusBadRequest, api.Invalid, "The body could not be read.", err)
		return
	}
	if len(body) > MaxBody {
		refuse(w, r, o, dev, http.StatusRequestEntityTooLarge, api.TooLarge, fmt.Sprintf("A report is at most %d bytes.", MaxBody), nil)
		return
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		refuse(w, r, o, dev, http.StatusBadRequest, api.Invalid, "The body is not a report envelope.", err)
		return
	}
	if env.Reader != reader.Name {
		refuse(w, r, o, dev, http.StatusBadRequest, api.Invalid, "This address takes the toolshed reader's reports.", fmt.Errorf("reader %q", env.Reader))
		return
	}
	if !slices.Contains(reader.Versions, env.Version) {
		o.Seen(ctx, "version")
		o.Log.InfoContext(ctx, "report.refused", "component", "tender", "device", dev.ID, "reason", "version", "version", env.Version, "takes", reader.Version)
		api.JSON(w, http.StatusConflict, map[string]any{"version": reader.Version})
		return
	}
	if env.At.IsZero() {
		refuse(w, r, o, dev, http.StatusBadRequest, api.Invalid, "The envelope has no time.", nil)
		return
	}
	rep, err := Parse(env.Version, env.Report)
	if err != nil {
		refuse(w, r, o, dev, http.StatusBadRequest, api.Invalid, fmt.Sprintf("The report is not version %d of the toolshed reader's.", env.Version), err)
		return
	}
	if rep.ScannedAt.IsZero() {
		rep.ScannedAt = env.At
	}
	// A machine goes by the host name it reports, else by the name its
	// certificate gives it.
	name := rep.Host
	if name == "" {
		name = dev.Name
	}
	m := machines.Machine{
		ID: dev.ID, Name: name, Person: dev.Person, Serial: dev.Serial, Fingerprint: dev.Fingerprint,
		CertNotAfter: dev.NotAfter.UTC(), ScannedAt: rep.ScannedAt.UTC(), ReceivedAt: o.Now().UTC(), Report: rep,
	}
	m.Report.ScannedAt = m.ScannedAt
	kept, err := o.Store.Put(ctx, m)
	if err != nil {
		o.Seen(ctx, "failed")
		o.Log.ErrorContext(ctx, "report.failed", "component", "tender", "device", dev.ID, "error", err.Error())
		api.Fail(w, r, http.StatusInternalServerError, api.Internal, "", nil)
		return
	}
	if !kept {
		o.Seen(ctx, "older")
		o.Log.InfoContext(ctx, "report.older", "component", "tender", "device", dev.ID, "scanned_at", m.ScannedAt.Format(time.RFC3339))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	o.Seen(ctx, "kept")
	o.Log.InfoContext(ctx, "report.kept", "component", "tender", "device", dev.ID, "apps", len(rep.Apps), "plugins", len(rep.Plugins),
		"skills", len(rep.Skills), "mcp_servers", len(rep.MCPServers), "certificate_expires", m.CertNotAfter.Format(time.RFC3339))
	w.WriteHeader(http.StatusNoContent)
}

// Parse reads a report of version, refusing a field that version lacks,
// a list longer than the reader's cap, or a string longer than MaxString.
func Parse(version int, raw json.RawMessage) (reader.Report, error) {
	var rep reader.Report
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		return reader.Report{}, err
	}
	if version < 2 && rep.Host != "" {
		return reader.Report{}, errors.New(`json: unknown field "host" in version 1`)
	}
	for name, n := range map[string]int{"apps": len(rep.Apps), "plugins": len(rep.Plugins), "marketplaces": len(rep.Marketplaces), "skills": len(rep.Skills), "agents": len(rep.Agents), "mcpServers": len(rep.MCPServers)} {
		if n > reader.MaxItems {
			return reader.Report{}, fmt.Errorf("%s holds %d items; the limit is %d", name, n, reader.MaxItems)
		}
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	if longest(v) > MaxString {
		return reader.Report{}, fmt.Errorf("a string is longer than %d bytes", MaxString)
	}
	return rep, nil
}

func longest(v any) int {
	n := 0
	switch t := v.(type) {
	case string:
		n = len(t)
	case []any:
		for _, e := range t {
			n = max(n, longest(e))
		}
	case map[string]any:
		for k, e := range t {
			n = max(n, len(k), longest(e))
		}
	}
	return n
}

func refuse(w http.ResponseWriter, r *http.Request, o Options, dev device.Device, status int, code, msg string, err error) {
	o.Seen(r.Context(), "invalid")
	attrs := []any{"component", "tender", "device", dev.ID, "reason", msg}
	if err != nil {
		attrs = append(attrs, "error", err.Error())
	}
	o.Log.WarnContext(r.Context(), "report.refused", attrs...)
	api.Fail(w, r, status, code, msg, nil)
}

func every(d time.Duration) string {
	switch {
	case d <= 0:
		return "1h"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	default:
		return fmt.Sprintf("%ds", d/time.Second)
	}
}

// version is the newest report version both Toolshed and the device
// write, from the versions the device's ask lists. A device that lists
// none writes version 1; one that shares none is answered Toolshed's
// newest, which it says it cannot write.
func version(header string) int {
	if strings.TrimSpace(header) == "" {
		return 1
	}
	best := 0
	for _, f := range strings.Split(header, ",") {
		v, err := strconv.Atoi(strings.TrimSpace(f))
		if err == nil && v > best && slices.Contains(reader.Versions, v) {
			best = v
		}
	}
	if best == 0 {
		return reader.Version
	}
	return best
}

// Look is what the reader looks for beside the tools it knows: every
// command line and desktop app the shed admits, so a report holds each
// one a pack could hand out.
type Look struct {
	// CLIs names the command lines, for a reader that takes no Tools.
	CLIs  []string      `json:"clis"`
	Tools []reader.Tool `json:"tools"`
}

func look(s *shed.Shed) Look {
	l := Look{CLIs: []string{}, Tools: []reader.Tool{}}
	for _, t := range s.Tools {
		switch t.Kind {
		case shed.CLI:
			l.CLIs = append(l.CLIs, t.Name)
			l.Tools = append(l.Tools, reader.Tool{Name: t.Name, Kind: reader.KindCLI, Aliases: t.Aliases})
		case shed.App:
			l.Tools = append(l.Tools, reader.Tool{Name: t.Name, Kind: reader.KindDesktop, Aliases: t.Aliases})
		}
	}
	return l
}

package tender

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/orchard-suite/platformkit/v3/device"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/ports/registry"
	"github.com/orchard-suite/toolshed/reader/keep"
)

// ToolsPath is where a device asks which tools its person holds, and
// FilesPath where it gets one's files, by digest.
const (
	ToolsPath = Path + "/tools"
	FilesPath = Path + "/files/{sha256}"
)

// Lists is the estate's signed list and its files.
type Lists interface {
	Current() *registry.List
	File(ctx context.Context, f keep.File) (io.ReadCloser, error)
}

// Keep are what the keeping routes need.
type Keep struct {
	Lists Lists
	// Held names the tools a person's laptop holds, by id.
	Held func(ctx context.Context, person string) ([]string, error)
	// Kept is told each machine that asks.
	Kept func(ctx context.Context, machine, person string, list int64) error
	Log  *slog.Logger
}

// Tools answers a device with the signed list as the estate built it and
// the ids of the tools its person holds. It says nothing the machine must
// trust Toolshed for: what may be installed is in the list, and the
// estate's key signed that.
func (k Keep) Tools(w http.ResponseWriter, r *http.Request) {
	dev, l, held, ok := k.asks(w, r)
	if !ok {
		return
	}
	if err := k.Kept(r.Context(), dev.ID, dev.Person, l.List.Serial); err != nil {
		k.Log.WarnContext(r.Context(), "tools.unmarked", "component", "tender", "device", dev.ID, "error", err.Error())
	}
	body, err := json.Marshal(keep.Answer{Person: dev.Person, List: l.Raw, Signature: l.Signature, Held: held})
	if err != nil {
		api.Fail(w, r, http.StatusInternalServerError, api.Internal, "", nil)
		return
	}
	sum := sha256.Sum256(body)
	mark := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", mark)
	// A proxy that packs the answer marks the tag weak; it is the same answer.
	if strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == mark {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	k.Log.InfoContext(r.Context(), "tools.answered", "component", "tender", "device", dev.ID, "held", len(held), "list", l.List.Serial)
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// File gives a device a file of a tool its person holds, and no other.
func (k Keep) File(w http.ResponseWriter, r *http.Request) {
	dev, l, held, ok := k.asks(w, r)
	if !ok {
		return
	}
	for _, t := range l.List.Tools {
		if !slices.Contains(held, t.ID()) {
			continue
		}
		for _, f := range t.Files {
			if f.SHA256 != r.PathValue("sha256") {
				continue
			}
			body, err := k.Lists.File(r.Context(), f)
			if err != nil {
				k.Log.ErrorContext(r.Context(), "file.failed", "component", "tender", "device", dev.ID, "tool", t.ID(), "error", err.Error())
				api.Fail(w, r, http.StatusBadGateway, api.Unavailable, "The estate's registry did not give the file.", nil)
				return
			}
			defer body.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
			n, err := io.Copy(w, body)
			k.Log.InfoContext(r.Context(), "file.sent", "component", "tender", "device", dev.ID, "tool", t.ID(), "version", t.Version, "bytes", n, "whole", err == nil && n == f.Size)
			return
		}
	}
	api.Fail(w, r, http.StatusNotFound, api.NotFound, "No tool this machine's person holds has that file.", nil)
}

// asks reads who a device's request is for, and answers it when it cannot
// be. The machine keeps what it has on any answer but a whole one.
func (k Keep) asks(w http.ResponseWriter, r *http.Request) (device.Device, *registry.List, []string, bool) {
	dev, ok := device.From(r.Context())
	if !ok {
		api.Fail(w, r, http.StatusUnauthorized, api.SignIn, "A device signs its request with its certificate's key.", nil)
		return dev, nil, nil, false
	}
	api.SetCaller(r.Context(), api.Caller{Kind: "device", Name: dev.ID})
	if !strings.Contains(dev.Person, "@") {
		api.Fail(w, r, http.StatusForbidden, api.Forbidden, "This machine's certificate names no person, so it holds no one's tools.", nil)
		return dev, nil, nil, false
	}
	l := k.Lists.Current()
	if l == nil {
		api.Fail(w, r, http.StatusServiceUnavailable, api.Unavailable, "Toolshed has not read the estate's list yet.", nil)
		return dev, nil, nil, false
	}
	held, err := k.Held(r.Context(), dev.Person)
	if err != nil {
		k.Log.ErrorContext(r.Context(), "tools.failed", "component", "tender", "device", dev.ID, "error", err.Error())
		api.Fail(w, r, http.StatusBadGateway, api.Unavailable, "The person's groups could not be read.", nil)
		return dev, nil, nil, false
	}
	return dev, l, held, true
}

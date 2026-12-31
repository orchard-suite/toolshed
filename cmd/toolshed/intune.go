package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/orchard-suite/toolshed/internal/azure"
	"github.com/orchard-suite/toolshed/internal/render/intune"
)

// intuneCommand plans or applies a shed's laptop packs to Intune.
func intuneCommand(verb, path string, stdout, stderr io.Writer) int {
	s := loadShed(path, stderr)
	if s == nil {
		return 1
	}
	if s.Installers.Intune == nil {
		fmt.Fprintf(stderr, "%s: installers.intune is not set; nothing to render\n", path)
		return 1
	}
	warn(path, s, stderr)
	r, err := intune.Of(s)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, sk := range r.Skipped {
		fmt.Fprintf(stdout, "skip    %s: %s: %s\n", sk.Pack, sk.Tool, sk.Why)
	}
	tenant := s.Installers.Intune.Tenant
	token, err := graphToken(tenant)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	g := intune.HTTP{Token: token}
	prefix := s.Installers.Intune.Prefix
	show := func(ch intune.Change) {
		fmt.Fprintf(stdout, "%-7s %s: %s\n", ch.Action, ch.Collection, ch.Name)
		if len(ch.Groups) > 0 {
			fmt.Fprintf(stdout, "        assigned to %s\n", strings.Join(ch.Groups, ", "))
		}
		if len(ch.Exclude) > 0 {
			fmt.Fprintf(stdout, "        excluding   %s\n", strings.Join(ch.Exclude, ", "))
		}
	}
	if verb == "plan" {
		plan, err := intune.Plan(ctx, g, prefix, r.Objects)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, ch := range plan {
			show(ch)
		}
		return 0
	}
	if _, err := intune.Apply(ctx, g, prefix, r.Objects, show); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// graphToken signs in to Graph with GRAPH_TOKEN, else the workload
// identity, and refuses a token for any tenant but the shed's.
func graphToken(tenant string) (func(context.Context) (string, error), error) {
	if t := os.Getenv("GRAPH_TOKEN"); t != "" {
		if tid := tokenTenant(t); !strings.EqualFold(tid, tenant) {
			return nil, fmt.Errorf("GRAPH_TOKEN is for tenant %q, and the shed names %q", tid, tenant)
		}
		return func(context.Context) (string, error) { return t, nil }, nil
	}
	id, err := azure.FromEnv()
	if err != nil {
		return nil, errors.New("set GRAPH_TOKEN, or the workload identity: " + err.Error())
	}
	if !strings.EqualFold(id.TenantID, tenant) {
		return nil, fmt.Errorf("the workload identity is in tenant %q, and the shed names %q", id.TenantID, tenant)
	}
	return azure.Tokens(id, intune.GraphAudience), nil
}

// tokenTenant reads the tenant a token was issued in, without checking
// its signature: Graph checks that.
func tokenTenant(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		TID string `json:"tid"`
	}
	_ = json.Unmarshal(b, &claims)
	return claims.TID
}

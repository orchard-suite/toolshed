// Package gate checks the bearer tokens on the machine door. A token is
// a service token an administrator makes for one job with one role
// (toolshed token), kept as a hash in the estate's settings and shown
// once.
package gate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/orchard-suite/toolshed/internal/api"
)

// Roles. A viewer reads and an admin also changes. A decider reads
// nothing: it only says that a change that waited got its yes.
const (
	Viewer  = "viewer"
	Admin   = "admin"
	Decider = "decider"
)

// lets says whether a token of role holds is let through where need is
// asked.
func lets(holds, need string) bool { return holds == need || holds == Admin && need == Viewer }

func isRole(r string) bool { return r == Viewer || r == Admin || r == Decider }

// Prefix starts every service token, so a scanner and a person can tell
// what leaked.
const Prefix = "toolshed_svc_"

// Token is one token the gate knows.
type Token struct {
	Name string
	Role string
	hash [32]byte
}

// Gate knows the estate's tokens.
type Gate struct {
	tokens []Token
}

// Parse reads tokens as lines or ;-separated entries of
// <name>:<role>:<sha256 hex of the token>.
func Parse(s string) ([]Token, error) {
	var out []Token
	names := map[string]bool{}
	for _, entry := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ';' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		parts := strings.Split(entry, ":")
		if len(parts) != 3 {
			return nil, fmt.Errorf("want <name>:<role>:<sha256 hex>, got an entry with %d parts", len(parts))
		}
		name, role, hexed := parts[0], parts[1], parts[2]
		if !isRole(role) {
			return nil, fmt.Errorf("token %s: role %q: want viewer, admin, or decider", name, role)
		}
		if names[name] {
			return nil, fmt.Errorf("token %s is listed twice", name)
		}
		names[name] = true
		raw, err := hex.DecodeString(hexed)
		if err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("token %s: want the token's sha256 as 64 hex characters", name)
		}
		t := Token{Name: name, Role: role}
		copy(t.hash[:], raw)
		out = append(out, t)
	}
	return out, nil
}

// New is a gate over tokens.
func New(tokens []Token) *Gate { return &Gate{tokens: tokens} }

// Mint makes a new token and the settings line that admits it.
func Mint(name, role string) (token, line string, err error) {
	if !isRole(role) {
		return "", "", fmt.Errorf("role %q: want viewer, admin, or decider", role)
	}
	if name == "" || strings.ContainsAny(name, ":;\n") {
		return "", "", fmt.Errorf("a token's name is one word with no : or ;")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = Prefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	return token, name + ":" + role + ":" + hex.EncodeToString(sum[:]), nil
}

type tokenKey struct{}

// From is the token a request was let in with.
func From(ctx context.Context) (Token, bool) {
	t, ok := ctx.Value(tokenKey{}).(Token)
	return t, ok
}

// Need lets a request through when its token holds role.
func (g *Gate) Need(role string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := g.find(r.Header.Get("Authorization"))
		if !ok {
			SignIn(w, r)
			return
		}
		api.SetCaller(r.Context(), api.Caller{Kind: "service", Name: t.Name})
		if !lets(t.Role, role) {
			api.Fail(w, r, http.StatusForbidden, api.Forbidden, "This needs the "+role+" role; token "+t.Name+" holds "+t.Role+".", nil)
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey{}, t)))
	})
}

// Known lets a request through when its token is one the gate knows,
// whatever its role.
func (g *Gate) Known(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := g.find(r.Header.Get("Authorization"))
		if !ok {
			SignIn(w, r)
			return
		}
		api.SetCaller(r.Context(), api.Caller{Kind: "service", Name: t.Name})
		h.ServeHTTP(w, r)
	})
}

// SignIn refuses a request that holds no token the gate knows.
func SignIn(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="toolshed"`)
	api.Fail(w, r, http.StatusUnauthorized, api.SignIn, "Send a Toolshed token as Authorization: Bearer. An administrator makes one with toolshed token.", nil)
}

func (g *Gate) find(header string) (Token, bool) {
	secret, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !strings.HasPrefix(secret, Prefix) {
		return Token{}, false
	}
	sum := sha256.Sum256([]byte(secret))
	for _, t := range g.tokens {
		if subtle.ConstantTimeCompare(sum[:], t.hash[:]) == 1 {
			return t, true
		}
	}
	return Token{}, false
}

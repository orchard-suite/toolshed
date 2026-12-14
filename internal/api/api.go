// Package api is the plumbing every route shares: the one error body,
// request ids, the access log, list cursors, and the route declarations
// the API's definition is generated from.
package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// Codes from the suite's list.
const (
	Invalid     = "invalid"
	SignIn      = "sign_in"
	Forbidden   = "forbidden"
	NotFound    = "not_found"
	Conflict    = "conflict"
	TooLarge    = "too_large"
	Internal    = "internal"
	Unavailable = "unavailable"
)

// Body is the one error body.
type Body struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	RequestID string `json:"requestId"`
	Details   any    `json:"details,omitempty"`
}

// JSON writes v with status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Fail writes the error body. A 500 never shows its message.
func Fail(w http.ResponseWriter, r *http.Request, status int, code, msg string, details any) {
	if status >= 500 && code == Internal {
		msg = "Something went wrong inside Toolshed. The request id finds it in the log."
		details = nil
	}
	JSON(w, status, Body{Error: msg, Code: code, RequestID: RequestID(r.Context()), Details: details})
}

type ctxKey int

const (
	requestKey ctxKey = iota
	callerKey
)

// RequestID is the request's id.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey).(string)
	return id
}

// NewID is a new random id, 26 characters of Crockford base32 like a ULID,
// time first so ids sort by when they were made.
func NewID() string {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	_, _ = rand.Read(b[6:])
	out := make([]byte, 26)
	var acc uint64
	bits, j := 0, 0
	for _, c := range b {
		acc = acc<<8 | uint64(c)
		bits += 8
		for bits >= 5 && j < 26 {
			bits -= 5
			out[j] = alphabet[(acc>>uint(bits))&31]
			j++
		}
	}
	for j < 26 {
		out[j] = alphabet[(acc<<uint(5-bits))&31]
		j++
		bits = 0
	}
	return string(out)
}

// Caller says who a request came from, for the access log. The gate and
// the device door fill it in.
type Caller struct {
	// Kind is service, device, or none.
	Kind string
	Name string
}

// SetCaller records who the request came from.
func SetCaller(ctx context.Context, c Caller) {
	if p, ok := ctx.Value(callerKey).(*Caller); ok {
		*p = c
	}
}

// Serve wraps a door: a request id on every answer, and one access line
// per request.
func Serve(h http.Handler, door string, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 128 {
			id = NewID()
		}
		w.Header().Set("X-Request-Id", id)
		caller := &Caller{Kind: "none"}
		ctx := context.WithValue(context.WithValue(r.Context(), requestKey, id), callerKey, caller)
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		r = r.WithContext(ctx)
		h.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		level := slog.LevelInfo
		if rec.status >= 500 {
			level = slog.LevelError
		}
		log.Log(ctx, level, "http.request", "component", "api", "request_id", id, "method", r.Method, "route", route,
			"status", rec.status, "duration_ms", time.Since(start).Milliseconds(), "door", door, "caller", caller.Kind)
	})
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Page is a list's answer.
type Page[T any] struct {
	Items []T     `json:"items"`
	Next  *string `json:"next"`
}

// Limit reads a list's limit: 50 when absent, at most 500.
func Limit(r *http.Request) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return 50, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 500 {
		return 0, false
	}
	return n, true
}

// Cursor makes an opaque cursor of the last key a page held.
func Cursor(last string) *string {
	c := base64.RawURLEncoding.EncodeToString([]byte(last))
	return &c
}

// After reads a cursor back to the key it holds.
func After(cursor string) (string, bool) {
	if cursor == "" {
		return "", true
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	return string(b), err == nil
}

// Issue is one bad input, for details.issues.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Issues is details for bad input.
func Issues(is ...Issue) map[string]any { return map[string]any{"issues": is} }

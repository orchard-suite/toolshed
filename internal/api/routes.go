package api

import (
	"net/http"
	"sort"
	"strings"
)

// Route is one declared route. The API's definition is generated from
// these, so it cannot say what the routes do not.
type Route struct {
	Method, Path string
	Summary      string
	// Role is the role it needs: viewer or admin, device for a device's
	// post, or empty for a route open to every caller.
	Role    string
	Query   []Param
	Answer  string
	Handler http.Handler
}

// Param is one query parameter.
type Param struct {
	Name, Description string
}

// Mount serves every route on mux.
func Mount(mux interface{ Handle(string, http.Handler) }, routes []Route) {
	for _, r := range routes {
		mux.Handle(r.Method+" "+r.Path, r.Handler)
	}
}

// OpenAPI is the API's definition, OpenAPI 3.1, from its routes.
func OpenAPI(title, version string, routes []Route) map[string]any {
	paths := map[string]map[string]any{}
	sorted := append([]Route{}, routes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Path+sorted[i].Method < sorted[j].Path+sorted[j].Method })
	for _, r := range sorted {
		op := map[string]any{
			"summary":     r.Summary,
			"operationId": operationID(r),
			"responses": map[string]any{
				"default": map[string]any{"description": "The error body", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}},
			},
		}
		ok := map[string]any{"description": r.Answer}
		if r.Answer == "" {
			ok["description"] = "Done"
		}
		op["responses"].(map[string]any)["200"] = ok
		if r.Role != "" {
			op["x-required-role"] = r.Role
		}
		var params []map[string]any
		for _, seg := range strings.Split(r.Path, "/") {
			if strings.HasPrefix(seg, "{") {
				params = append(params, map[string]any{"name": strings.Trim(seg, "{}"), "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		for _, q := range r.Query {
			params = append(params, map[string]any{"name": q.Name, "in": "query", "description": q.Description, "schema": map[string]any{"type": "string"}})
		}
		if params != nil {
			op["parameters"] = params
		}
		if paths[r.Path] == nil {
			paths[r.Path] = map[string]any{}
		}
		paths[r.Path][strings.ToLower(r.Method)] = op
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": title, "version": version},
		"paths":   paths,
		"components": map[string]any{
			"schemas": map[string]any{
				"Error": map[string]any{
					"type":     "object",
					"required": []string{"error", "code", "requestId"},
					"properties": map[string]any{
						"error":     map[string]any{"type": "string"},
						"code":      map[string]any{"type": "string"},
						"requestId": map[string]any{"type": "string"},
						"details":   map[string]any{"type": "object"},
					},
				},
			},
			"securitySchemes": map[string]any{
				"bearer": map[string]any{"type": "http", "scheme": "bearer"},
				"device": map[string]any{"type": "http", "scheme": "Device", "description": "A JWS the device signs with its certificate's key"},
			},
		},
	}
}

func operationID(r Route) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(r.Method))
	for _, seg := range strings.Split(r.Path, "/") {
		seg = strings.Trim(seg, "{}")
		for _, part := range strings.FieldsFunc(seg, func(c rune) bool { return c == '-' || c == '.' || c == '_' }) {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

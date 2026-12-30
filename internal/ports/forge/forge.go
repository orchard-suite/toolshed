// Package forge keeps the shed file where people review it: one file on
// one branch of a repository, on GitHub or GitLab. It reads the file, and
// writes a new version of it over the one it read, never over another's.
package forge

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrMoved is a write over a version that is no longer the newest.
var ErrMoved = errors.New("the shed file changed while this was written")

// ErrNotFound is a file the branch does not hold.
var ErrNotFound = errors.New("the forge holds no such file")

// Repo is one repository's branch.
type Repo struct {
	api    string
	path   string
	branch string
	gitlab bool
	token  func(context.Context) (string, error)
	client *http.Client
}

// Settings name the repository and how to sign in to it.
type Settings struct {
	// Repo is github:<owner>/<repo>, or gitlab:<host>/<path>.
	Repo   string
	Branch string
	// Token signs in, unless a GitHub App does.
	Token string
	// App, Installation, and Key are a GitHub App's id, its installation
	// on the repository's account, and its private key, PEM.
	App, Installation, Key string
	Client                 *http.Client
	// API is the forge's API address; empty is the forge's own.
	API string
}

// Open checks the settings and answers the repository.
func Open(s Settings) (*Repo, error) {
	kind, rest, _ := strings.Cut(s.Repo, ":")
	r := &Repo{branch: s.Branch, client: s.Client, api: s.API}
	if r.branch == "" {
		r.branch = "main"
	}
	if r.client == nil {
		r.client = &http.Client{Timeout: 20 * time.Second}
	}
	switch kind {
	case "github":
		if strings.Count(rest, "/") != 1 {
			return nil, fmt.Errorf("%q: want github:<owner>/<repo>", s.Repo)
		}
		r.path = rest
		if r.api == "" {
			r.api = "https://api.github.com"
		}
	case "gitlab":
		host, path, ok := strings.Cut(rest, "/")
		if !ok || path == "" {
			return nil, fmt.Errorf("%q: want gitlab:<host>/<path>", s.Repo)
		}
		r.gitlab, r.path = true, path
		if r.api == "" {
			r.api = "https://" + host + "/api/v4"
		}
	default:
		return nil, fmt.Errorf("%q: want github:<owner>/<repo> or gitlab:<host>/<path>", s.Repo)
	}
	switch {
	case s.Token != "":
		r.token = func(context.Context) (string, error) { return s.Token, nil }
	case s.App != "" && s.Installation != "" && s.Key != "" && !r.gitlab:
		key, err := parseKey(s.Key)
		if err != nil {
			return nil, err
		}
		r.token = (&appToken{repo: r, app: s.App, installation: s.Installation, key: key}).get
	default:
		return nil, errors.New("want a token, or a GitHub App's id, installation, and private key")
	}
	return r, nil
}

// File is one version of a file.
type File struct {
	Content []byte
	// Rev is what a write over this version names.
	Rev string
}

// Read answers the newest version of the file at path.
func (r *Repo) Read(ctx context.Context, path string) (File, error) {
	if r.gitlab {
		var got struct {
			Content string `json:"content"`
			Last    string `json:"last_commit_id"`
		}
		if err := r.do(ctx, http.MethodGet, r.project()+"/repository/files/"+url.PathEscape(path)+"?ref="+url.QueryEscape(r.branch), nil, &got); err != nil {
			return File{}, err
		}
		b, err := base64.StdEncoding.DecodeString(got.Content)
		return File{Content: b, Rev: got.Last}, err
	}
	var got struct {
		Content string `json:"content"`
		SHA     string `json:"sha"`
	}
	if err := r.do(ctx, http.MethodGet, r.contents(path)+"?ref="+url.QueryEscape(r.branch), nil, &got); err != nil {
		return File{}, err
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(got.Content, "\n", ""))
	return File{Content: b, Rev: got.SHA}, err
}

// Write commits content over the version rev names, and answers the
// commit's page. A file that moved since is ErrMoved.
func (r *Repo) Write(ctx context.Context, path string, content []byte, rev, message string) (string, error) {
	encoded := base64.StdEncoding.EncodeToString(content)
	if r.gitlab {
		var got struct {
			URL string `json:"web_url"`
		}
		body := map[string]any{"branch": r.branch, "commit_message": message, "actions": []map[string]any{
			{"action": "update", "file_path": path, "content": encoded, "encoding": "base64", "last_commit_id": rev},
		}}
		err := r.do(ctx, http.MethodPost, r.project()+"/repository/commits", body, &got)
		return got.URL, err
	}
	var got struct {
		Commit struct {
			URL string `json:"html_url"`
		} `json:"commit"`
	}
	body := map[string]any{"branch": r.branch, "message": message, "content": encoded, "sha": rev}
	err := r.do(ctx, http.MethodPut, r.contents(path), body, &got)
	return got.Commit.URL, err
}

func (r *Repo) project() string { return "/projects/" + url.PathEscape(r.path) }

func (r *Repo) contents(path string) string { return "/repos/" + r.path + "/contents/" + path }

func (r *Repo) do(ctx context.Context, method, path string, body, out any) error {
	token, err := r.token(ctx)
	if err != nil {
		return fmt.Errorf("sign in to the forge: %w", err)
	}
	return r.call(ctx, method, path, token, body, out)
}

func (r *Repo) call(ctx context.Context, method, path, token string, body, out any) error {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.api+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode < 300:
		return json.Unmarshal(b, out)
	case resp.StatusCode == http.StatusNotFound && method == http.MethodGet:
		return ErrNotFound
	// GitHub answers 409 to a sha that is not the newest. GitLab answers
	// 400 and says so in words.
	case resp.StatusCode == http.StatusConflict, r.gitlab && resp.StatusCode == http.StatusBadRequest && bytes.Contains(b, []byte("changed")):
		return ErrMoved
	}
	return fmt.Errorf("the forge answered %d", resp.StatusCode)
}

func parseKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the GitHub App's key holds no PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	any, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the GitHub App's key: %w", err)
	}
	key, ok := any.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the GitHub App's key is not RSA")
	}
	return key, nil
}

// appToken is a GitHub App installation's token, made again before it ends.
type appToken struct {
	repo              *Repo
	app, installation string
	key               *rsa.PrivateKey

	mu    sync.Mutex
	token string
	until time.Time
}

func (a *appToken) get(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.token != "" && now.Before(a.until) {
		return a.token, nil
	}
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	unsigned := enc(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + enc(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.app})
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	var got struct {
		Token   string    `json:"token"`
		Expires time.Time `json:"expires_at"`
	}
	// The token carries what the app was granted, for this repository
	// alone: an app granted the shed and pins files by path (GitHub's
	// Single file permission) can write nothing else.
	body := map[string]any{"repositories": []string{a.repo.path[strings.Index(a.repo.path, "/")+1:]}}
	if err := a.repo.call(ctx, http.MethodPost, "/app/installations/"+url.PathEscape(a.installation)+"/access_tokens", unsigned+"."+base64.RawURLEncoding.EncodeToString(sig), body, &got); err != nil {
		return "", err
	}
	a.token, a.until = got.Token, got.Expires.Add(-5*time.Minute)
	return a.token, nil
}

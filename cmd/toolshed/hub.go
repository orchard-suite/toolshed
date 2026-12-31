package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// known reads what a Vantage hub holds that a shed may name. The estate's
// own pipeline runs it as the shed changes, so a file that names a layer
// nobody wrote never lands.
func known(hub string) (shed.Known, error) {
	var k shed.Known
	at, err := url.JoinPath(hub, "/api/v1/stack/words")
	if err != nil {
		return k, fmt.Errorf("the hub's address: %w", err)
	}
	token := os.Getenv("VANTAGE_TOKEN")
	if token == "" {
		return k, fmt.Errorf("set VANTAGE_TOKEN: a token that may read %s", hub)
	}
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return k, fmt.Errorf("the hub's address: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return k, fmt.Errorf("read the hub: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return k, fmt.Errorf("read the hub: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return k, fmt.Errorf("read the hub: %s: %.200s", res.Status, body)
	}
	if err := json.Unmarshal(body, &k); err != nil {
		return k, fmt.Errorf("read the hub's answer: %w", err)
	}
	return k, nil
}

func printChart(hub string, stdout, stderr io.Writer) int {
	k, err := known(hub)
	if err == nil {
		var b []byte
		if b, err = k.ChartYAML(); err == nil {
			_, err = stdout.Write(b)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

package entra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// A mail address can sit on more than one account, so a person must never
// be answered with the groups of another who carries theirs.
func TestAPersonNeverGetsAnotherAccountsGroups(t *testing.T) {
	type account struct {
		ID     string `json:"id"`
		SignIn string `json:"userPrincipalName"`
	}
	other := account{"other", "b@example.com"}
	own := account{"own", "A@example.com"}
	for name, c := range map[string]struct {
		found []account
		want  []string
		fails bool
	}{
		"the sign-in name wins, wherever it is listed": {[]account{other, own}, []string{"group-of-own"}, false},
		"a mail on one account finds it":               {[]account{other}, []string{"group-of-other"}, false},
		"a mail on two accounts finds neither":         {[]account{other, {"third", "c@example.com"}}, nil, true},
		"nobody is in no group":                        {[]account{}, []string{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var value any = c.found
				if id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/users/"), "/checkMemberGroups"); ok {
					value = []string{"group-of-" + id}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"value": value})
			}))
			defer graph.Close()
			d := Directory{Base: graph.URL, Token: func(context.Context) (string, error) { return "t", nil }}
			got, err := d.Members(context.Background(), "a@example.com", []string{"g"})
			if (err != nil) != c.fails || !slices.Equal(got, c.want) {
				t.Errorf("got %v, %v; want %v", got, err, c.want)
			}
		})
	}
}

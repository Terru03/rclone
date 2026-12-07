package mailru

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/mailru/api"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/lib/pacer"
	"github.com/rclone/rclone/lib/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestDirMoveRefusesAccountRoot(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.NoError(t, json.NewEncoder(w).Encode(api.ItemInfoResponse{
			Status: 200,
			Body:   api.ListItem{Kind: "folder", Home: r.URL.Query().Get("home")},
		}))
	}))
	defer server.Close()
	ctx := context.Background()

	newDestination := func(root string) *Fs {
		return &Fs{
			root:   root,
			srv:    rest.NewClient(server.Client()).SetRoot(server.URL),
			source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"}),
			pacer:  fs.NewPacer(ctx, pacer.NewDefault(pacer.MinSleep(time.Millisecond))),
		}
	}

	for _, tc := range []struct{ name, sourceRoot, destinationRoot, destination string }{
		{"from account root", "", "", "destination"},
		{"to account root", "source", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			err := newDestination(tc.destinationRoot).DirMove(ctx, &Fs{root: tc.sourceRoot}, "", tc.destination)
			require.ErrorContains(t, err, "can't move root directory")
			require.Equal(t, before, calls.Load())
		})
	}

	err := newDestination("destination").DirMove(ctx, &Fs{root: "source"}, "", "")
	require.ErrorIs(t, err, fs.ErrorDirExists)
}

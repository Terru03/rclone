package mailru

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/mailru/api"
	"github.com/rclone/rclone/backend/mailru/mrhash"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/lib/multipart"
	"github.com/rclone/rclone/lib/pacer"
	"github.com/rclone/rclone/lib/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestNormalizePathsForMailruRequests(t *testing.T) {
	const nfd = "cafe\u0301"
	const nfc = "caf\u00e9"
	ctx := context.Background()
	calls := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.Method {
		case http.MethodPost:
			body, err := io.ReadAll(r.Body)
			if !assert.NoError(t, err) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			assert.Contains(t, string(body), "/"+nfc+"\x00")
			assert.NotContains(t, string(body), nfd)
			_, _ = w.Write([]byte{api.MkdirResultOK})
		case http.MethodGet:
			assert.Equal(t, "/"+nfc+"/doc.txt", r.URL.Query().Get("home"))
			assert.NoError(t, json.NewEncoder(w).Encode(api.ItemInfoResponse{
				Status: 200,
				Body: api.ListItem{
					Kind: "file",
					Home: "/" + nfc + "/doc.txt",
					Hash: hex.EncodeToString(make([]byte, mrhash.Size)),
				},
			}))
		default:
			t.Errorf("unexpected request %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	f := &Fs{
		srv:        rest.NewClient(server.Client()).SetRoot(server.URL),
		source:     oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"}),
		pacer:      fs.NewPacer(ctx, pacer.NewDefault(pacer.MinSleep(time.Millisecond))),
		metaURL:    server.URL,
		metaExpiry: time.Now().Add(time.Hour),
	}

	require.NoError(t, f.Mkdir(ctx, nfd))
	o, err := f.NewObject(ctx, nfd+"/doc.txt")
	require.NoError(t, err)
	assert.Equal(t, nfd+"/doc.txt", o.Remote())
	moved, err := f.Move(ctx, o, nfc+"/doc.txt")
	require.NoError(t, err)
	assert.Equal(t, nfc+"/doc.txt", moved.Remote())
	assert.Equal(t, int32(3), calls.Load())
}

// TestUploadRetry checks that an upload from a seekable pooled buffer
// whose first attempt fails with a retriable error is retried with the
// full body rather than the drained reader.
func TestUploadRetry(t *testing.T) {
	content := bytes.Repeat([]byte("mailru"), 512)
	wantHash := mrhash.Sum(content)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		if attempts.Add(1) == 1 {
			// Drop the connection so the client sees a retriable error
			conn, _, err := w.(http.Hijacker).Hijack()
			require.NoError(t, err)
			_ = conn.Close()
			return
		}
		assert.Equal(t, content, body, "retried upload should re-send the full body")
		_, _ = w.Write([]byte(hex.EncodeToString(wantHash) + "\n"))
	}))
	defer server.Close()

	ctx := context.Background()
	f := &Fs{
		srv:         rest.NewClient(server.Client()),
		source:      oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"}),
		pacer:       fs.NewPacer(ctx, pacer.NewDefault(pacer.MinSleep(time.Millisecond), pacer.MaxSleep(10*time.Millisecond))),
		shardURL:    server.URL,
		shardExpiry: time.Now().Add(time.Hour),
	}
	o := &Object{fs: f, remote: "remote"}

	rw := multipart.NewRW()
	defer func() { _ = rw.Close() }()
	_, err := rw.Write(content)
	require.NoError(t, err)

	gotHash, err := o.upload(ctx, rw, int64(len(content)))
	require.NoError(t, err)
	assert.Equal(t, wantHash, gotHash)
	assert.Equal(t, int32(2), attempts.Load(), "expected exactly one failed attempt and one retry")
}

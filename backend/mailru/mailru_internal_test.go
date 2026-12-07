package mailru

import (
	"bytes"
	"context"
	"encoding/hex"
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

func TestSetModTimeKeepsCachedTimeOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status byte
	}{
		{"rejected", api.AddResultInvalidName},
		{"accepted", api.AddResultOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			oldTime := time.Unix(100, 0)
			newTime := time.Unix(200, 125)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				data := api.NewBinReader(r.Body)
				assert.Equal(t, int64(api.OperationAddFile), data.ReadPu32())
				assert.Zero(t, data.ReadPu32())
				assert.Equal(t, "/file\x00", string(data.ReadBytesByLength()))
				assert.Zero(t, data.ReadULong())
				assert.Equal(t, newTime.Unix(), data.ReadDate().Unix())
				assert.NoError(t, data.Error())
				_, _ = w.Write([]byte{tc.status})
			}))
			defer server.Close()
			f := &Fs{
				srv:        rest.NewClient(server.Client()),
				source:     oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"}),
				pacer:      fs.NewPacer(ctx, pacer.NewDefault(pacer.MinSleep(time.Millisecond))),
				metaURL:    server.URL,
				metaExpiry: time.Now().Add(time.Hour),
			}
			o := &Object{
				fs: f, remote: "file", hasMetaData: true, modTime: oldTime,
				mrHash: make([]byte, mrhash.Size),
			}

			err := o.SetModTime(ctx, newTime)
			if tc.status == api.AddResultOK {
				require.NoError(t, err)
				assert.Equal(t, newTime.Truncate(time.Second), o.ModTime(ctx))
			} else {
				require.ErrorIs(t, err, ErrorInvalidName)
				assert.Equal(t, oldTime, o.ModTime(ctx))
			}
		})
	}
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

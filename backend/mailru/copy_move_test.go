package mailru

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/mailru/api"
	"github.com/rclone/rclone/backend/mailru/mrhash"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/lib/encoder"
	"github.com/rclone/rclone/lib/pacer"
	"github.com/rclone/rclone/lib/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestServerSideCopyAndMoveUseSourceEncoding(t *testing.T) {
	for _, op := range []string{"copy", "move"} {
		t.Run(op, func(t *testing.T) {
			ctx := context.Background()
			const srcName, dstName = "draft?notes", "final:notes"
			srcEncoding, dstEncoding := encoder.EncodeQuestion, encoder.EncodeColon
			srcWire := "/" + srcEncoding.FromStandardName(srcName)
			dstWire := "/" + dstEncoding.FromStandardName(dstName)
			modTime := time.Unix(100, 0)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/m1/file":
					assert.Equal(t, dstWire, r.URL.Query().Get("home"))
					assert.NoError(t, json.NewEncoder(w).Encode(api.ItemInfoResponse{
						Status: 200,
						Body: api.ListItem{
							Kind: "file", Home: dstWire, Mtime: uint64(modTime.Unix()),
							Hash: hex.EncodeToString(make([]byte, mrhash.Size)),
						},
					}))
				case r.Method == http.MethodPost && r.URL.Path == "/api/m1/file/copy" && op == "copy":
					body, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					values, err := url.ParseQuery(string(body))
					assert.NoError(t, err)
					assert.Equal(t, srcWire, values.Get("home"))
					assert.NoError(t, json.NewEncoder(w).Encode(api.GenericBodyResponse{Status: 200, Body: dstWire}))
				case r.Method == http.MethodPost && op == "move":
					data := api.NewBinReader(r.Body)
					assert.Equal(t, int64(api.OperationRename), data.ReadPu32())
					assert.Zero(t, data.ReadPu32())
					assert.Equal(t, srcWire+"\x00", string(data.ReadBytesByLength()))
					assert.Zero(t, data.ReadPu32())
					assert.Equal(t, dstWire+"\x00", string(data.ReadBytesByLength()))
					assert.NoError(t, data.Error())
					_, _ = w.Write([]byte{api.MoveResultOK})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			f := &Fs{
				opt:        Options{Enc: dstEncoding},
				srv:        rest.NewClient(server.Client()).SetRoot(server.URL),
				source:     oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"}),
				pacer:      fs.NewPacer(ctx, pacer.NewDefault(pacer.MinSleep(time.Millisecond))),
				metaURL:    server.URL,
				metaExpiry: time.Now().Add(time.Hour),
			}
			src := &Object{fs: &Fs{opt: Options{Enc: srcEncoding}}, remote: srcName, modTime: modTime}
			copyOrMove := f.Copy
			if op == "move" {
				copyOrMove = f.Move
			}
			got, err := copyOrMove(ctx, src, dstName)
			require.NoError(t, err)
			require.Equal(t, dstName, got.Remote())
		})
	}
}

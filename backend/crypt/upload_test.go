package crypt

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/local"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/hash"
	"github.com/rclone/rclone/fs/object"
	"github.com/stretchr/testify/require"
)

func TestPutRequestsHashDuringUpload(t *testing.T) {
	ctx := t.Context()
	dst, err := local.NewFs(ctx, "local", t.TempDir(), configmap.Simple{})
	require.NoError(t, err)
	cipher, err := newCipher(NameEncryptionOff, "", "", false, nil)
	require.NoError(t, err)
	f := &Fs{Fs: dst, cipher: cipher}
	const content = "encrypted upload fixture"
	src := object.NewStaticObjectInfo("source.txt", time.Now(), int64(len(content)), true, nil, nil)
	callerHashes := hash.NewHashSet(hash.SHA256)
	option := &fs.HashesOption{Hashes: callerHashes}
	var uploadHashes hash.Set
	put := func(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {
		for _, option := range options {
			if hashes, ok := option.(*fs.HashesOption); ok && hashes.Hashes.Count() > 0 {
				uploadHashes = hashes.Hashes
			}
		}
		return dst.Put(ctx, in, src, options...)
	}

	got, err := f.put(ctx, strings.NewReader(content), src, []fs.OpenOption{option}, put)
	require.NoError(t, err)
	require.True(t, uploadHashes.Contains(dst.Hashes().GetOne()), "missing verification hash in %v", uploadHashes)
	require.True(t, callerHashes.SubsetOf(uploadHashes))
	require.Equal(t, callerHashes, option.Hashes)
	reader, err := got.Open(ctx)
	require.NoError(t, err)
	defer reader.Close()
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, content, string(data))
}

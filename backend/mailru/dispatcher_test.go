package mailru

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestReadBodyWordPreservesReadError(t *testing.T) {
	res := &http.Response{Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}
	word, err := readBodyWord(res)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Empty(t, word)

	res.Body = io.NopCloser(strings.NewReader("https://meta.example/ extra\r\n"))
	word, err = readBodyWord(res)
	require.NoError(t, err)
	require.Equal(t, "https://meta.example/", word)

	res.Body = io.NopCloser(strings.NewReader(" \r\n"))
	_, err = readBodyWord(res)
	require.ErrorContains(t, err, "empty reply from dispatcher")
}

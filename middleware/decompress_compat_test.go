package middleware

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

type trackedCompressedBody struct {
	io.Reader
	closed bool
}

func (b *trackedCompressedBody) Close() error {
	b.closed = true
	return nil
}

func encodeRequestBody(t *testing.T, encoding string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	var writer io.WriteCloser
	switch encoding {
	case "gzip":
		writer = gzip.NewWriter(&buf)
	case "br":
		writer = brotli.NewWriter(&buf)
	case "zstd":
		var err error
		writer, err = zstd.NewWriter(&buf)
		require.NoError(t, err)
	default:
		return payload
	}
	_, err := writer.Write(payload)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func TestDecompressRequestCompatibility(t *testing.T) {
	oldLimit := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = oldLimit })
	for _, encoding := range []string{"", "identity", "custom", "gzip", "br", "zstd"} {
		for _, oversized := range []bool{false, true} {
			name := encoding + "/small"
			payload := []byte(`{"model":"custom","temperature":0,"stream":false}`)
			if oversized {
				name = encoding + "/oversized"
				payload = bytes.Repeat([]byte("a"), (1<<20)+1)
			}
			t.Run(name, func(t *testing.T) {
				body := &trackedCompressedBody{Reader: bytes.NewReader(encodeRequestBody(t, encoding, payload))}
				router := gin.New()
				router.Use(DecompressRequestMiddleware())
				router.POST("/v1/chat/completions", func(c *gin.Context) {
					defer c.Request.Body.Close()
					got, err := io.ReadAll(c.Request.Body)
					if oversized {
						if encoding == "zstd" {
							require.Error(t, err)
						} else {
							var limitErr *http.MaxBytesError
							require.True(t, errors.As(err, &limitErr))
							require.EqualValues(t, 1<<20, limitErr.Limit)
						}
					} else {
						require.NoError(t, err)
						require.Equal(t, payload, got)
					}
					wantEncoding := encoding
					if encoding == "gzip" || encoding == "br" || encoding == "zstd" {
						wantEncoding = ""
					}
					require.Equal(t, wantEncoding, c.GetHeader("Content-Encoding"))
					c.Status(http.StatusOK)
				})
				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", body)
				req.Header.Set("Content-Encoding", encoding)
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, req)
				require.Equal(t, http.StatusOK, recorder.Code)
				require.True(t, body.closed)
			})
		}
	}
}

func TestDecompressRequestRejectsZstdWindowAboveRequestLimit(t *testing.T) {
	oldLimit := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = oldLimit })

	var compressed bytes.Buffer
	writer, err := zstd.NewWriter(&compressed, zstd.WithWindowSize(2<<20))
	require.NoError(t, err)
	_, err = writer.Write(bytes.Repeat([]byte("a"), 2<<20))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	body := &trackedCompressedBody{Reader: bytes.NewReader(compressed.Bytes())}
	var readErr error
	router := gin.New()
	router.Use(DecompressRequestMiddleware())
	router.POST("/", func(c *gin.Context) {
		_, readErr = io.ReadAll(c.Request.Body)
		_ = c.Request.Body.Close()
		c.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodPost, "/", body)
	request.Header.Set("Content-Encoding", "zstd")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.Error(t, readErr)
	require.True(t, body.closed)
}

func TestDecompressRequestCorruptZstdAndSkippedBodies(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			body := &trackedCompressedBody{Reader: bytes.NewBufferString("invalid zstd")}
			router := gin.New()
			router.Use(DecompressRequestMiddleware())
			router.Any("/", func(c *gin.Context) {
				defer c.Request.Body.Close()
				got, err := io.ReadAll(c.Request.Body)
				if method == http.MethodGet {
					require.NoError(t, err)
					require.Equal(t, "invalid zstd", string(got))
					require.Equal(t, "zstd", c.GetHeader("Content-Encoding"))
				} else {
					require.Error(t, err)
				}
				c.Status(http.StatusBadRequest)
			})
			req := httptest.NewRequest(method, "/", body)
			req.Header.Set("Content-Encoding", "zstd")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.True(t, body.closed)
		})
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = &http.Request{Method: http.MethodPost, Header: http.Header{"Content-Encoding": {"zstd"}}}
	DecompressRequestMiddleware()(ctx)
	require.Nil(t, ctx.Request.Body)
}

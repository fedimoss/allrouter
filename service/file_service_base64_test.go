package service

import (
	"bytes"
	stdbase64 "encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 5; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: byte(255 - x*17),
				G: byte(250 - y*23),
				B: byte(248 - (x+y)*19),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestMediaBase64VariantsAndValidation(t *testing.T) {
	pngBytes := testPNGBytes(t)
	stdB64 := stdbase64.StdEncoding.EncodeToString(pngBytes)
	urlB64 := stdbase64.URLEncoding.EncodeToString(pngBytes)
	require.Contains(t, urlB64, "-")
	require.Contains(t, urlB64, "_")

	for _, tc := range []struct {
		name string
		data string
	}{
		{"standard padded", stdB64},
		{"standard unpadded", stdbase64.RawStdEncoding.EncodeToString(pngBytes)},
		{"url-safe padded", urlB64},
		{"url-safe unpadded", stdbase64.RawURLEncoding.EncodeToString(pngBytes)},
		{"data url with surrounding whitespace", "  data:image/png;base64, " + urlB64 + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(nil)
			source := types.NewBase64FileSource(tc.data, "image/png")

			cfg, format, err := GetImageConfig(c, source)
			require.NoError(t, err)
			assert.Equal(t, 5, cfg.Width)
			assert.Equal(t, 4, cfg.Height)
			assert.Equal(t, "png", format)

			normalized, mimeType, err := GetBase64Data(c, source)
			require.NoError(t, err)
			assert.Equal(t, "image/png", mimeType)
			assert.Equal(t, stdB64, normalized)

			imgCfg, imgFmt, clean, err := DecodeBase64ImageData(tc.data)
			require.NoError(t, err)
			assert.Equal(t, 5, imgCfg.Width)
			assert.Equal(t, 4, imgCfg.Height)
			assert.Equal(t, "png", imgFmt)
			assert.Equal(t, stdB64, clean)
		})
	}

	t.Run("normalize strips data url and whitespace", func(t *testing.T) {
		data, err := NormalizeBase64Data("  data:image/png;base64, " + urlB64 + "\n")
		require.NoError(t, err)
		assert.Equal(t, stdB64, data)
	})

	t.Run("malformed base64 is a media input error", func(t *testing.T) {
		corrupt := strings.Repeat("A", 75) + "!" + strings.Repeat("A", 20)
		c, _ := gin.CreateTestContext(nil)
		_, _, err := GetImageConfig(c, types.NewBase64FileSource(corrupt, "image/webp"))
		require.Error(t, err)
		assert.True(t, IsMediaInputError(err))

		_, _, _, err = DecodeBase64ImageData(corrupt)
		require.Error(t, err)
		assert.True(t, IsMediaInputError(err))

		_, err = NormalizeBase64Data(corrupt)
		require.Error(t, err)
		assert.True(t, IsMediaInputError(err))
	})

	t.Run("unsupported image bytes are a media input error", func(t *testing.T) {
		nonImage := stdbase64.StdEncoding.EncodeToString([]byte("not a valid image payload"))
		c, _ := gin.CreateTestContext(nil)
		_, _, err := GetImageConfig(c, types.NewBase64FileSource(nonImage, "image/webp"))
		require.Error(t, err)
		assert.True(t, IsMediaInputError(err))

		_, _, _, err = DecodeBase64ImageData(nonImage)
		require.Error(t, err)
		assert.True(t, IsMediaInputError(err))
	})
}

var _ = binding.JSON

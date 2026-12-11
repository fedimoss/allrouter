package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestHTTPClientsHaveIndependentTLSConfigs(t *testing.T) {
	previousSkipVerify, previousClient := common.TLSInsecureSkipVerify, httpClient
	common.TLSInsecureSkipVerify = true
	t.Cleanup(func() {
		ResetProxyClientCache()
		closeHttpClientIdleConnections(httpClient)
		httpClient = previousClient
		common.TLSInsecureSkipVerify = previousSkipVerify
	})

	InitHttpClient()
	directTransport := GetHttpClient().Transport.(*http.Transport)
	require.NotSame(t, common.InsecureTLSConfig, directTransport.TLSClientConfig)
	require.Equal(t, common.InsecureTLSConfig.InsecureSkipVerify, directTransport.TLSClientConfig.InsecureSkipVerify)
	directTransport.TLSClientConfig.ServerName = "direct-client.test"

	for _, proxyURL := range []string{
		"http://127.0.0.1:18080",
		"https://127.0.0.1:18443",
		"socks5://127.0.0.1:11080",
		"socks5h://127.0.0.1:11081",
	} {
		t.Run(proxyURL, func(t *testing.T) {
			client, err := NewProxyHttpClient(proxyURL)
			require.NoError(t, err)
			transport := client.Transport.(*http.Transport)
			require.NotSame(t, common.InsecureTLSConfig, transport.TLSClientConfig)
			require.NotSame(t, directTransport.TLSClientConfig, transport.TLSClientConfig)
			require.Equal(t, common.InsecureTLSConfig.ServerName, transport.TLSClientConfig.ServerName)
			require.True(t, transport.TLSClientConfig.InsecureSkipVerify)
			transport.TLSClientConfig.ServerName = "proxy-client.test"
			require.Equal(t, "direct-client.test", directTransport.TLSClientConfig.ServerName)
			cached, err := NewProxyHttpClient(proxyURL)
			require.NoError(t, err)
			require.Same(t, client, cached)

			insecureSettings := dto.ChannelSettings{TLSInsecureSkipVerify: true}
			insecureClient, err := GetHttpClientWithProxySettings(proxyURL, insecureSettings)
			require.NoError(t, err)
			require.NotSame(t, client, insecureClient)
			require.True(t, insecureClient.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify)
			cachedInsecure, err := GetHttpClientWithProxySettings(proxyURL, insecureSettings)
			require.NoError(t, err)
			require.Same(t, insecureClient, cachedInsecure)
			cachedSecure, err := NewProxyHttpClient(proxyURL)
			require.NoError(t, err)
			require.Same(t, client, cachedSecure)
		})
	}
}

func TestChannelTLSInsecureSettingIsOptIn(t *testing.T) {
	previousSkipVerify, previousClient := common.TLSInsecureSkipVerify, httpClient
	previousChannelClient := channelInsecureHTTPClient
	common.TLSInsecureSkipVerify = false
	t.Cleanup(func() {
		common.TLSInsecureSkipVerify = previousSkipVerify
		closeHttpClientIdleConnections(channelInsecureHTTPClient)
		httpClient = previousClient
		channelInsecureHTTPClient = previousChannelClient
	})
	InitHttpClient()
	secureClient := GetHttpClient()
	secureTransport := secureClient.Transport.(*http.Transport)
	require.Nil(t, secureTransport.TLSClientConfig)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	_, err := secureClient.Get(upstream.URL)
	require.Error(t, err)

	settings := dto.ChannelSettings{TLSInsecureSkipVerify: true}
	channelClient, err := GetHttpClientWithProxySettings("", settings)
	require.NoError(t, err)
	require.NotSame(t, secureClient, channelClient)
	require.True(t, channelClient.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify)
	resp, err := channelClient.Get(upstream.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	unchangedClient, err := GetHttpClientWithProxySettings("", dto.ChannelSettings{})
	require.NoError(t, err)
	require.Same(t, secureClient, unchangedClient)
	require.Same(t, secureTransport, unchangedClient.Transport.(*http.Transport))
}

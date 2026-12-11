package vertex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVertexRegionHostCompatibility(t *testing.T) {
	for _, test := range []struct {
		region, host string
	}{
		{"global", "aiplatform.googleapis.com"},
		{"", "aiplatform.googleapis.com"},
		{"us-central1", "us-central1-aiplatform.googleapis.com"},
		{"us", "aiplatform.us.rep.googleapis.com"},
		{"eu", "aiplatform.eu.rep.googleapis.com"},
	} {
		t.Run(test.region, func(t *testing.T) {
			region := test.region
			if region == "" {
				region = "global"
			}
			require.Equal(t, "https://"+test.host+"/v1", BuildAPIBaseURL("", "v1", "", test.region))
			require.Equal(t, "https://"+test.host+"/v1/projects/project/locations/"+region+
				"/publishers/google/models/gemini-model:generateContent",
				BuildGoogleModelURL("", "v1", "project", test.region, "gemini-model", "generateContent"))
			// Custom proxy URLs retain priority for every location and API version.
			require.Equal(t, "https://proxy.example/v1/projects/project/locations/"+region,
				BuildAPIBaseURL(" https://proxy.example/v1/ ", "v1", "project", test.region))
			require.Equal(t, "https://proxy.example/v1beta1/projects/project/locations/"+region+
				"/publishers/meta/models/model:rawPredict",
				BuildPublisherModelURL("https://proxy.example", "v1beta1", "project", test.region, "meta", "model", "rawPredict"))
		})
	}
}

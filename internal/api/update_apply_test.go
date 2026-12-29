package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpdateCheckMatchesReleaseArchiveWithoutVersionPrefix(t *testing.T) {
	archive := "goflow-agent_1.2.3_" + runtime.GOOS + "_" + runtime.GOARCH + map[bool]string{true: ".zip", false: ".tar.gz"}[runtime.GOOS == "windows"]
	response := buildUpdateCheckResponse("https://example.invalid/release", githubReleaseResponse{
		TagName: "v1.2.3",
		Assets: []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		}{
			{Name: archive, Size: 123, BrowserDownloadURL: "https://example.invalid/" + archive},
			{Name: "SHA256SUMS", Size: 64, BrowserDownloadURL: "https://example.invalid/SHA256SUMS"},
		},
	})
	if response.AssetSummary.MatchingArchive != archive || !response.AssetSummary.HasCurrentPlatform || !response.AssetSummary.HasChecksums {
		t.Fatalf("release archive should match normalized version without v prefix: %+v", response.AssetSummary)
	}
}

func TestUpdatePolicyAdvertisesInAppEndpointsAndStatus(t *testing.T) {
	t.Setenv("GOFLOW_UPDATE_STATUS_DIR", t.TempDir())
	t.Setenv("GOFLOW_DISABLE_UPDATE_CHECKS", "")
	server := NewServer(nil)

	policyResponse := httptest.NewRecorder()
	server.ServeHTTP(policyResponse, httptest.NewRequest(http.MethodGet, "/api/update-policy", nil))
	if policyResponse.Code != http.StatusOK {
		t.Fatalf("policy status = %d", policyResponse.Code)
	}
	policy := policyResponse.Body.String()
	for _, marker := range []string{`"/api/update-policy/apply"`, `"/api/update-policy/status"`, `"in_app_update":true`, `"status_endpoint":"/api/update-policy/status"`} {
		if !strings.Contains(policy, marker) {
			t.Errorf("policy missing %s: %s", marker, policy)
		}
	}

	statusResponse := httptest.NewRecorder()
	server.ServeHTTP(statusResponse, httptest.NewRequest(http.MethodGet, "/api/update-policy/status", nil))
	if statusResponse.Code != http.StatusOK || !strings.Contains(statusResponse.Body.String(), `"phase":"idle"`) {
		t.Fatalf("initial status = %d %s", statusResponse.Code, statusResponse.Body.String())
	}

	t.Setenv("GOFLOW_DISABLE_UPDATE_CHECKS", "1")
	applyResponse := httptest.NewRecorder()
	server.ServeHTTP(applyResponse, httptest.NewRequest(http.MethodPost, "/api/update-policy/apply", nil))
	if applyResponse.Code != http.StatusForbidden {
		t.Fatalf("disabled apply status = %d %s", applyResponse.Code, applyResponse.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("GOFLOW_UPDATE_STATUS_DIR"), "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"phase": "failed"`) || !strings.Contains(string(data), "disabled") {
		t.Fatalf("disabled apply should persist failed status: %s", data)
	}
}

package app

import "testing"

func TestIsNewerVersion(t *testing.T) {
	testCases := []struct {
		remote   string
		current  string
		expected bool
	}{
		{"1.0.0", "1.0.0", false},
		{"v1.0.0", "1.0.0", false},
		{"1.1.0", "1.0.0", true},
		{"v1.1.0", "1.0.0", true},
		{"1.10.0", "1.2.0", true},
		{"1.0.0", "1.1.0", false},
		{"", "1.0.0", false},
	}

	for _, tc := range testCases {
		if actual := isNewerVersion(tc.remote, tc.current); actual != tc.expected {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tc.remote, tc.current, actual, tc.expected)
		}
	}
}

func TestSelectInstallerAsset(t *testing.T) {
	assets := []gitHubAsset{
		{Name: "rag-assets.zip", BrowserDownloadURL: "https://example.com/rag.zip", Size: 100},
		{Name: "Studyloop-Setup.exe", BrowserDownloadURL: "https://example.com/setup.exe", Size: 200},
	}

	asset, ok := selectInstallerAsset(assets)
	if !ok || asset.BrowserDownloadURL != "https://example.com/setup.exe" || asset.Name != "Studyloop-Setup.exe" {
		t.Fatalf("selectInstallerAsset() = (%+v, %v), want Studyloop-Setup.exe", asset, ok)
	}

	if _, ok := selectInstallerAsset([]gitHubAsset{{Name: "notes.txt"}}); ok {
		t.Fatal("expected false when no installer asset is present")
	}
}

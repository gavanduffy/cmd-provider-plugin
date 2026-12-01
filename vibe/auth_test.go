package main

import "testing"

func TestVibeSignInURLsStayWithinTheirConfiguredBases(t *testing.T) {
	if err := configure([]byte("browser_base_url: https://auth.example\nbrowser_auth_api_base: https://api.example/api\n")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := configure(nil); err != nil {
			t.Errorf("reset plugin config: %v", err)
		}
	})

	if !validSignInURL("https://auth.example/vibe/sign-in/process-1") {
		t.Fatal("valid browser sign-in URL was rejected")
	}
	if !validPollURL("https://api.example/api/vibe/sign-in/process-1") {
		t.Fatal("valid API poll URL was rejected")
	}
	for _, raw := range []string{
		"https://auth.example.evil/vibe/sign-in/process-1",
		"https://user@auth.example/vibe/sign-in/process-1",
		"https://api.example/api-evil/vibe/sign-in/process-1",
		"https://api.example/api/%2e%2e/other",
	} {
		if validSignInURL(raw) || validPollURL(raw) {
			t.Errorf("untrusted URL was accepted: %s", raw)
		}
	}
}

package egress

import "testing"

func TestValidateURLBlocksInternalAddressesInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	for _, raw := range []string{
		"https://127.0.0.1/v1", "https://10.0.0.8/v1", "https://169.254.169.254/latest",
		"https://[::1]/v1", "https://localhost/v1", "https://service.internal/v1",
	} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("internal URL was accepted: %s", raw)
		}
	}
	for _, raw := range []string{"http://8.8.8.8/v1", "ftp://8.8.8.8/v1", "https://user@8.8.8.8/v1"} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("unsafe URL was accepted: %s", raw)
		}
	}
	if err := ValidateURL("https://8.8.8.8/v1"); err != nil {
		t.Fatalf("public HTTPS address rejected: %v", err)
	}
}

func TestDevelopmentAllowsLocalModelEndpoint(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	if err := ValidateURL("http://127.0.0.1:8081/v1"); err != nil {
		t.Fatalf("local development endpoint rejected: %v", err)
	}
}

package config

import "testing"

func TestValidateListenSecurity(t *testing.T) {
	cases := []struct {
		name    string
		listen  string
		secure  bool
		wantErr bool
	}{
		{"loopback ipv4 default", "127.0.0.1:8095", false, false},
		{"loopback ipv6", "[::1]:8095", false, false},
		{"localhost hostname", "localhost:8095", false, false},
		{"loopback with secure", "127.0.0.1:8095", true, false},
		{"all interfaces without secure", "0.0.0.0:8095", false, true},
		{"public ip without secure", "188.245.8.157:8095", false, true},
		{"public ip with secure", "188.245.8.157:8095", true, false},
		{"empty host (binds all)", ":8095", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{Listen: tc.listen, CookieSecure: tc.secure}
			err := c.ValidateListenSecurity()
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for listen=%q secure=%v", tc.listen, tc.secure)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for listen=%q secure=%v: %v", tc.listen, tc.secure, err)
			}
		})
	}
}

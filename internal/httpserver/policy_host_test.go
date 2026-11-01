package httpserver

import "testing"

func TestPolicyHost(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"www.doublefloor.me", "doublefloor.me"},
		{"doublefloor.me", "doublefloor.me"},
		{"www.Doublefloor.me:443", "doublefloor.me"},
		{"www.www.example.com", "www.example.com"},
		{"df.domostack.me", "df.domostack.me"},
		{"[::1]:443", "[::1]"},
		{"[::1]", "[::1]"},
		{"  Example.COM:8443 ", "example.com"},
	}
	for _, tc := range cases {
		if got := policyHost(tc.in); got != tc.want {
			t.Errorf("policyHost(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

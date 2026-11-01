package httpserver

import "strings"

// policyHost is the observation contract's normalized host.
// Trim, ASCII-lowercase, drop one leading www., then drop a trailing port.
// A bare IPv6 address is left intact. This is not Arbiter's narrower normalizeHost.
func policyHost(host string) string {
	host = strings.Trim(host, " \t")
	host = strings.ToLower(host)
	if strings.HasPrefix(host, "www.") {
		host = host[len("www."):]
	}
	return stripPolicyPort(host)
}

func stripPolicyPort(host string) string {
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return host
		}
		rest := host[end+1:]
		if rest == "" {
			return host
		}
		if len(rest) > 1 && rest[0] == ':' && allDigits(rest[1:]) {
			return host[:end+1]
		}
		return host
	}
	if strings.Count(host, ":") != 1 {
		return host
	}
	i := strings.IndexByte(host, ':')
	if i > 0 && allDigits(host[i+1:]) {
		return host[:i]
	}
	return host
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

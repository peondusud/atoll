package value

import "strings"

// The faults HTTPAddressFault names. None quotes the address, which may hold a secret.
const (
	faultControl = "a control character is in it"
	faultEscape  = "a % in it is not followed by two hexadecimal digits"
	faultNoHost  = "it names no host"
	faultBracket = "a bracket in its host is not closed, or is followed by something other than a port"
	faultPort    = "its port is no number"
	faultPortMax = "its port is past 65535"
)

// addressFaults are the faults HTTPAddressFault names.
var addressFaults = []string{faultControl, faultEscape, faultNoHost, faultBracket, faultPort, faultPortMax}

// HTTPAddressFault names what makes an address of the configuration, http:// or https://, one that no request can be
// sent to, and gives "" when the fixed table of specs.md §29.5 refuses nothing of it
// (conformance/vectors/http_address.json). The table is Atoll's own, the same in every version: it refuses only what
// no request can be made of, so a warning never names an address that works, and it misses addresses that fail
// another way. The fragment starts at the first "#", the query runs from the first "?" before it to the fragment, the
// authority ends at the first "/", "?" or "#", and the host and port are what follows its last "@". An address of
// another scheme has no fault: the schema refuses it.
func HTTPAddressFault(s string) string {
	rest, ok := strings.CutPrefix(s, "https://")
	if !ok {
		if rest, ok = strings.CutPrefix(s, "http://"); !ok {
			return ""
		}
	}
	rest, fragment, _ := strings.Cut(rest, "#")
	for i := 0; i < len(rest); i++ {
		if rest[i] < 0x20 || rest[i] == 0x7f {
			return faultControl
		}
	}
	rest, _, _ = strings.Cut(rest, "?")
	if !escapesHold(rest) || !escapesHold(fragment) {
		return faultEscape
	}
	authority, _, _ := strings.Cut(rest, "/")
	hostPort := authority[strings.LastIndexByte(authority, '@')+1:]
	port := ""
	switch {
	case hostPort == "" || hostPort == ":":
		return faultNoHost
	case hostPort[0] == '[':
		// What follows the last "]" is nothing, or a colon and the port. With no "]" it is the whole, which is neither.
		after := hostPort[strings.LastIndexByte(hostPort, ']')+1:]
		if after != "" && after[0] != ':' {
			return faultBracket
		}
		port = strings.TrimPrefix(after, ":")
	case !strings.Contains(hostPort, "["):
		if colon := strings.LastIndexByte(hostPort, ':'); colon >= 0 {
			port = hostPort[colon+1:]
		}
	}
	if countDigits(port) != len(port) {
		return faultPort
	}
	if number := strings.TrimLeft(port, "0"); len(number) > 5 || (len(number) == 5 && number > "65535") {
		return faultPortMax
	}
	return ""
}

// escapesHold says whether two hexadecimal digits follow every "%" of s.
func escapesHold(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && (i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2])) {
			return false
		}
	}
	return true
}

// isHex says whether c is a hexadecimal digit, of either case.
func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

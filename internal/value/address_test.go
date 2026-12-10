package value

import (
	"context"
	"errors"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

// addressVector is a case of conformance/vectors/http_address.json.
type addressVector struct {
	Address string `json:"address"`
	Refused *bool  `json:"refused"`
	Note    string `json:"note"`
}

// schemaTakes is the pattern of an address in schema/config.schema.json, http_url, without its empty string.
var schemaTakes = regexp.MustCompile(`^https?://[^ \t\r\n]+$`)

func TestHTTPAddressVectors(t *testing.T) {
	seen := map[string]bool{}
	refused := 0
	for i, v := range vectors.Load[addressVector](t, "http_address.json") {
		switch {
		case v.Refused == nil:
			t.Errorf("vector %d (%s): it does not say whether the address is refused", i, v.Note)
			continue
		case seen[v.Address]:
			t.Errorf("vector %d (%s): %q is there twice", i, v.Note, v.Address)
		}
		seen[v.Address] = true
		fault := HTTPAddressFault(v.Address)
		if (fault != "") != *v.Refused {
			t.Errorf("vector %d (%s): HTTPAddressFault(%q) = %q, want refused %v", i, v.Note, v.Address, fault, *v.Refused)
		}
		if fault != "" && !slices.Contains(addressFaults, fault) {
			t.Errorf("vector %d (%s): the fault %q is none of the table's", i, v.Note, fault)
		}
		if *v.Refused {
			refused++
		}
	}
	if refused == 0 {
		t.Error("no vector is refused")
	}
}

// The table refuses an address only when no request can be sent to it: a warning given to an address that works would
// mislead, where one that misses an address costs nothing (specs.md §24.4). So Go sends to none of the vectors the
// table refuses, as each of Atoll's senders makes its request of it.
func TestWhatTheTableRefusesGoSendsNothingTo(t *testing.T) {
	for _, v := range vectors.Load[addressVector](t, "http_address.json") {
		if v.Refused == nil || !*v.Refused {
			continue
		}
		for _, sent := range asSent(v.Address) {
			if goSends(sent) {
				t.Errorf("%s: the table refuses %q, and Go sends a request to %q", v.Note, v.Address, sent)
			}
		}
	}
}

// And Go does send to the vectors the table says nothing of that a server could answer: the test above would pass on
// a goSends that sends to nothing.
func TestGoSendsToWhatTheTableTakes(t *testing.T) {
	for _, address := range []string{
		"https://ntfy.sh/topic", "http://192.168.1.10:32400", "http://[::1]:8096", "http://user:pw@host:8080/x",
		"http://host:", "http://:8080/", "http://host:0000065535/", "http://host/?q=%zz", "http://host/#a\u0001b", "http://host/a b", "http://a@b:c@host/",
	} {
		if fault := HTTPAddressFault(address); fault != "" {
			t.Errorf("HTTPAddressFault(%q) = %q", address, fault)
		}
		for _, sent := range asSent(address) {
			if !goSends(sent) {
				t.Errorf("Go sends no request to %q, made of %q", sent, address)
			}
		}
	}
}

// asSent gives the URLs Atoll makes a request of for an address: ntfy's is the address whole, and a media server's
// and Gotify's add a path to it, each its own way (internal/alerts, internal/notify). An address the schema refuses
// reaches none of them, and is given whole alone.
func asSent(address string) []string {
	if !schemaTakes.MatchString(address) {
		return []string{address}
	}
	return []string{
		address,
		strings.TrimRight(address, "/") + "/library/sections/all/refresh?path=%2Fsrv%2Fpool",
		strings.TrimSuffix(address, "/") + "/message",
	}
}

// goSends says whether Go would send a request to a URL: net/url reads it, net/http makes a request of it, and the
// transport reaches the dial of an address whose port is one. Nothing is dialed, and no name is resolved.
func goSends(raw string) bool {
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return false
	}
	dialed := errors.New("dialed")
	transport := &http.Transport{DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if _, err := net.LookupPort(network, port); err != nil {
			return nil, err
		}
		return nil, dialed
	}}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return errors.Is(err, dialed)
}

func FuzzHTTPAddress(f *testing.F) {
	for _, v := range vectors.Load[addressVector](f, "http_address.json") {
		f.Add(v.Address)
	}
	f.Fuzz(func(t *testing.T, s string) {
		fault := HTTPAddressFault(s)
		if fault == "" {
			return
		}
		if !slices.Contains(addressFaults, fault) {
			t.Fatalf("HTTPAddressFault(%q) = %q, none of the table's", s, fault)
		}
		if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
			t.Fatalf("HTTPAddressFault(%q) = %q, of an address of another scheme", s, fault)
		}
		for _, sent := range asSent(s) {
			if goSends(sent) {
				t.Fatalf("the table refuses %q (%s), and Go sends a request to %q", s, fault, sent)
			}
		}
	})
}

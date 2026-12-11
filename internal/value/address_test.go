package value

import (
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

// tableFaults are the faults HTTPAddressFault names.
func tableFaults() []string {
	return []string{faultControl, faultEscape, faultNoHost, faultBracket, faultPort, faultPortMax}
}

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
		if fault != "" && !slices.Contains(tableFaults(), fault) {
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

// The table says nothing of an address a server could answer, odd as it may look: a warning given to an address that
// works would mislead (specs.md §24.4). That Go sends a request to each of them, and to none the table refuses, is
// checked where requests are made (internal/alerts), as the pure core imports no network package.
func TestTheTableTakesWhatAServerCouldAnswer(t *testing.T) {
	for _, address := range []string{
		"https://ntfy.sh/topic", "http://192.168.1.10:32400", "http://[::1]:8096", "http://user:pw@host:8080/x",
		"http://host:", "http://:8080/", "http://host:0000065535/", "http://host/?q=%zz", "http://host/#a\u0001b", "http://host/a b", "http://a@b:c@host/",
	} {
		if fault := HTTPAddressFault(address); fault != "" {
			t.Errorf("HTTPAddressFault(%q) = %q", address, fault)
		}
	}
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
		if !slices.Contains(tableFaults(), fault) {
			t.Fatalf("HTTPAddressFault(%q) = %q, none of the table's", s, fault)
		}
		if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
			t.Fatalf("HTTPAddressFault(%q) = %q, of an address of another scheme", s, fault)
		}
	})
}

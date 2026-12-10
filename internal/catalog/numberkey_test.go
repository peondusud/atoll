package catalog

import (
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

// numberKeyOf is the key of the view's inode numbers as the catalog holds it, and its row's text.
func numberKeyOf(t *testing.T, file string) ([32]byte, string) {
	t.Helper()
	db, err := Open(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	key, err := ViewNumberKey(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	if err := db.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key = 'view_number_key'").Scan(&text); err != nil {
		t.Fatal(err)
	}
	return key, text
}

// The key of the view's inode numbers is drawn when the catalog is made, 32 bytes at random in hexadecimal, and stays:
// neither init run again nor a command that opens the catalog draws another, so that the numbers are the same from a
// mount to the next; two pools have two keys (specs.md §9, §21.2).
func TestInitDrawsTheKeyOfTheViewsNumbers(t *testing.T) {
	// Made, and read with no command's opening between: init itself draws the key.
	made := filepath.Join(t.TempDir(), "made.db")
	if _, err := Create(t.Context(), made, "p"); err != nil {
		t.Fatal(err)
	}
	if key, text := numberKeyOf(t, made); len(text) != 64 || hex.EncodeToString(key[:]) != text || key == ([32]byte{}) {
		t.Fatalf("the key init drew: %q, read as %x", text, key)
	}
	db, file := newPool(t)
	key, text := numberKeyOf(t, file)
	if len(text) != 64 || hex.EncodeToString(key[:]) != text || key == ([32]byte{}) {
		t.Fatalf("the key %q, read as %x", text, key)
	}
	if _, err := Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	again, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	if kept, _ := numberKeyOf(t, file); kept != key {
		t.Errorf("init run again and an opening drew another key: %x, then %x", key, kept)
	}
	if got := countOf(t, db, "SELECT count(*) FROM meta WHERE key = 'view_number_key'"); got != 1 {
		t.Errorf("%d rows of the key", got)
	}
	other := filepath.Join(t.TempDir(), "other.db")
	if _, err := Create(t.Context(), other, "q"); err != nil {
		t.Fatal(err)
	}
	if second, _ := numberKeyOf(t, other); second == key {
		t.Errorf("two pools drew one key: %x", key)
	}
}

// A catalog a release before the key made has none: the first command that opens it draws one, init run again too,
// and so does a catalog whose row is no key; the key then stays (specs.md §9).
func TestACatalogWithNoKeyOfTheViewsNumbersDrawsOne(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		draw      func(t *testing.T, file string)
	}{
		{"none, opened", "", opened},
		{"none, init run again", "", func(t *testing.T, file string) {
			t.Helper()
			if created, err := Create(t.Context(), file, "p"); err != nil || created {
				t.Fatalf("init again: %v, %v", created, err)
			}
		}},
		{"too short", strings.Repeat("ab", 31), opened},
		{"too long", strings.Repeat("ab", 33), opened},
		{"upper case", strings.Repeat("AB", 32), opened},
		{"one digit in upper case", strings.Repeat("ab", 31) + "aB", opened},
		{"no hexadecimal digit", strings.Repeat("ab", 31) + "ag", opened},
		{"a digit past f", strings.Repeat("ab", 31) + "a{", opened},
		{"a character before 0", strings.Repeat("ab", 31) + "a/", opened},
		{"a character between 9 and a", strings.Repeat("ab", 31) + "a:", opened},
		{"a character before a", strings.Repeat("ab", 31) + "a`", opened},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, file := newPool(t)
			if tc.row == "" {
				exec(t, db, "DELETE FROM meta WHERE key = 'view_number_key'")
			} else {
				exec(t, db, "UPDATE meta SET value = ? WHERE key = 'view_number_key'", tc.row)
			}
			if _, err := ViewNumberKey(t.Context(), db); err == nil || !strings.Contains(err.Error(), "view_number_key") {
				t.Fatalf("a catalog with no key gave one: %v", err)
			}
			tc.draw(t, file)
			key, text := numberKeyOf(t, file)
			if len(text) != 64 || text == tc.row || key == ([32]byte{}) {
				t.Fatalf("the key drawn: %q", text)
			}
			opened(t, file)
			if kept, _ := numberKeyOf(t, file); kept != key {
				t.Errorf("the key drawn did not stay: %x, then %x", key, kept)
			}
		})
	}
}

// opened opens the catalog as a command does, and closes it.
func opened(t *testing.T, file string) {
	t.Helper()
	db, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// The bounds of a key's text: every hexadecimal digit, lower case, is one.
func TestParseNumberKey(t *testing.T) {
	key, ok := parseNumberKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if !ok || key[0] != 0x01 || key[7] != 0xef || key[31] != 0xef {
		t.Errorf("every digit: %v, %x", ok, key)
	}
	if _, ok := parseNumberKey(""); ok {
		t.Error("no text is a key")
	}
}

// A catalog whose query fails has no key to give.
func TestViewNumberKeyOfAClosedCatalog(t *testing.T) {
	db, _ := newPool(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ViewNumberKey(t.Context(), db); err == nil {
		t.Error("a closed catalog gave a key")
	}
}

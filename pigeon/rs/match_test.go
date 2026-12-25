package rs

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// The browser's copy and Python's zfec have to make exactly the same spares. All three check this file.
func TestSameAsTheOthers(t *testing.T) {
	raw, err := os.ReadFile("../same.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Pieces, Spares []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatal("too few")
	}
	for _, c := range cases {
		data := make([][]byte, len(c.Pieces))
		for i, p := range c.Pieces {
			if data[i], err = hex.DecodeString(p); err != nil {
				t.Fatal(err)
			}
		}
		code, err := New(len(data), len(data)+len(c.Spares))
		if err != nil {
			t.Fatal(err)
		}
		got, err := code.Spares(data)
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			if hex.EncodeToString(got[i]) != c.Spares[i] {
				t.Fatalf("spare %d of %d+%d differs", i, len(data), len(c.Spares))
			}
		}
	}
}

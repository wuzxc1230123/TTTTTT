package secret

import (
	"crypto/rand"
	"errors"
	"testing"
)

func box(t *testing.T) *Key {
	t.Helper()
	k, err := New([]byte(rand.Text() + rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestOpenRefusesWhatItWasNotSealedFor(t *testing.T) {
	a, other := box(t), box(t)
	sealed := a.Seal("site:1:credential", []byte("value"))

	if got, err := a.Open("site:1:credential", sealed); err != nil || string(got) != "value" {
		t.Fatalf("round trip: %q, %v", got, err)
	}
	if _, err := a.Open("site:2:credential", sealed); !errors.Is(err, ErrCorrupt) {
		t.Errorf("another site: %v", err)
	}
	if _, err := a.Open("site:1:login_session", sealed); !errors.Is(err, ErrCorrupt) {
		t.Errorf("another column: %v", err)
	}
	if _, err := other.Open("site:1:credential", sealed); !errors.Is(err, ErrWrongKey) {
		t.Errorf("another master key: %v", err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := a.Open("site:1:credential", sealed); !errors.Is(err, ErrCorrupt) {
		t.Errorf("tampered: %v", err)
	}
}

func TestNewRefusesAShortMasterKey(t *testing.T) {
	if _, err := New(make([]byte, 31)); err == nil {
		t.Error("31 bytes accepted")
	}
}

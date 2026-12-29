package password

import "testing"

func TestArgon2IDHashAndVerify(t *testing.T) {
	hasher := Argon2ID{}
	encoded, err := hasher.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	matched, err := hasher.Verify(encoded, "correct horse battery staple")
	if err != nil || !matched {
		t.Fatalf("expected password to match, matched=%v err=%v", matched, err)
	}
	matched, err = hasher.Verify(encoded, "wrong password")
	if err != nil || matched {
		t.Fatalf("expected password mismatch, matched=%v err=%v", matched, err)
	}
}

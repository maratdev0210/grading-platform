package auth

import (
	"strings"
	"testing"
)

func TestPasswordHashVerification(t *testing.T) {
	password := "a sufficiently long secret"
	first, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || strings.Contains(first, password) {
		t.Fatal("password hashes must have independent salts and hide plaintext")
	}
	if !VerifyPassword(password, first) || VerifyPassword("wrong password", first) {
		t.Fatal("password verification returned an incorrect result")
	}
	if VerifyPassword(password, "$argon2id$broken") {
		t.Fatal("malformed hash was accepted")
	}
}

func TestSessionTokensAreOpaqueAndUnique(t *testing.T) {
	first, firstHash, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	second, secondHash, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || firstHash == secondHash {
		t.Fatal("session tokens must be independent of their stored digests")
	}
	derived, err := SessionTokenHash(first)
	if err != nil || derived != firstHash {
		t.Fatal("token digest does not match")
	}
	if _, err := SessionTokenHash("not-a-token"); err == nil {
		t.Fatal("invalid token was accepted")
	}
}

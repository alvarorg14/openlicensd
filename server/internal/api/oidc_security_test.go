package api

import "testing"

func TestOIDCReturnToRejectsExternalURLs(t *testing.T) {
	for _, value := range []string{"//evil.example", "/%2fevil.example", "/\\evil.example", "/%5cevil.example", "/%09/evil.example", "https://evil.example", "/ok%0d%0aLocation:evil"} {
		if got := sanitizeReturnTo(value); got != "" {
			t.Errorf("unsafe return_to %q accepted as %q", value, got)
		}
	}
	if got := sanitizeReturnTo("/licenses?status=active"); got != "/licenses?status=active" {
		t.Fatalf("relative return path rejected: %q", got)
	}
}
func TestOIDCFlowEncryptionBindsStateAndBrowser(t *testing.T) {
	key, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	other, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	state, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	payload := oidcFlowPayload{Nonce: "nonce", Verifier: "verifier", ReturnTo: "/licenses"}
	ciphertext, err := encryptOIDCFlow(key, state, payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decryptOIDCFlow(key, state, ciphertext)
	if err != nil || decoded != payload {
		t.Fatalf("decrypt: %+v %v", decoded, err)
	}
	if _, err = decryptOIDCFlow(other, state, ciphertext); err == nil {
		t.Fatal("wrong browser key accepted")
	}
	if _, err = decryptOIDCFlow(key, "other-state", ciphertext); err == nil {
		t.Fatal("wrong state accepted")
	}
	ciphertext[len(ciphertext)-1] ^= 1
	if _, err = decryptOIDCFlow(key, state, ciphertext); err == nil {
		t.Fatal("tampering accepted")
	}
}

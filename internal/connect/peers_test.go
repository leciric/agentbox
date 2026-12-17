package connect

import (
	"testing"
	"time"
)

func TestClientKeyProofsVerify(t *testing.T) {
	k, err := NewClientKey()
	if err != nil {
		t.Fatal(err)
	}
	again, err := DecodeClientKey(EncodeClientKey(k))
	if err != nil || !again.Equal(k) {
		t.Fatalf("the key doesn't round-trip: %v", err)
	}
	now := time.Now()
	proof, err := DPoPProof(k, "POST", "https://ab-x.example/connect/redeem?q=1", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var seen Nonces
	p, err := VerifyDPoP(proof, "POST", "https://ab-x.example/connect/redeem", now, &seen)
	if err != nil {
		t.Fatal(err)
	}
	if p.JKT != ClientThumbprint(k) {
		t.Fatalf("jkt %s, want %s", p.JKT, ClientThumbprint(k))
	}
	if _, err := VerifyDPoP(proof, "POST", "https://ab-x.example/connect/redeem", now, &seen); err == nil {
		t.Fatal("a proof was accepted twice")
	}
	if _, err := VerifyDPoP(proof, "GET", "https://ab-y.example/connect/redeem", now, &Nonces{}); err == nil {
		t.Fatal("a proof for another request was accepted")
	}
}

package connect

import "testing"

func TestSealOpensOnlyWithTheKeyItWasSealedTo(t *testing.T) {
	k, _ := NewClientKey()
	other, _ := NewClientKey()
	x, y := ClientPublic(k)
	sealed, err := SealTo(x, y, []byte("the secret"))
	if err != nil {
		t.Fatal(err)
	}
	again, _ := SealTo(x, y, []byte("the secret"))
	if again == sealed {
		t.Fatal("two seals of the same text are the same")
	}
	got, err := Open(k, sealed)
	if err != nil || string(got) != "the secret" {
		t.Fatalf("opened %q, %v", got, err)
	}
	if _, err := Open(other, sealed); err == nil {
		t.Fatal("another key opened it")
	}
	b, _ := b64.DecodeString(sealed)
	b[len(b)-1] ^= 1
	if _, err := Open(k, b64.EncodeToString(b)); err == nil {
		t.Fatal("a changed seal opened")
	}
	if _, err := SealTo("AAAA", y, nil); err == nil {
		t.Fatal("sealed to a short key")
	}
}

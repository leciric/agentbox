package redact

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// The values here are made up for the tests.
const (
	stripe = "s3cr3t-Value_42/x+y"
	dbPass = `pa"ss<w>rd&!`
)

func learnTest(t *testing.T, ks ...Known) {
	t.Helper()
	ForgetAll()
	t.Cleanup(ForgetAll)
	Learn(ks)
}

func TestMaskReplacesValuesAndTheirEncodings(t *testing.T) {
	learnTest(t, Known{"STRIPE_KEY", stripe}, Known{"DB_PASSWORD", dbPass}, Known{"SHORT", "abc"})
	ph := KnownPlaceholder("STRIPE_KEY")
	quoted, _ := json.Marshal(dbPass)
	for name, in := range map[string]string{
		"raw":              "export STRIPE_KEY=" + stripe + "\n",
		"twice":            stripe + " and " + stripe,
		"base64":           base64.StdEncoding.EncodeToString([]byte(stripe)),
		"base64url":        base64.RawURLEncoding.EncodeToString([]byte(stripe)),
		"base64 in text 0": base64.StdEncoding.EncodeToString([]byte(stripe + ":more text")),
		"base64 in text 1": base64.StdEncoding.EncodeToString([]byte("u:" + stripe + "!")),
		"base64 in text 2": base64.StdEncoding.EncodeToString([]byte("us:" + stripe)),
		"query":            "https://x.test/?key=" + url.QueryEscape(stripe),
		"path":             "https://x.test/" + url.PathEscape(stripe),
	} {
		out := Mask(in)
		if strings.Contains(out, stripe) || !strings.Contains(out, ph) {
			t.Errorf("%s: %q is not masked: %q", name, in, out)
		}
	}
	if out := Mask(`{"p":` + string(quoted) + `}`); out != `{"p":"`+KnownPlaceholder("DB_PASSWORD")+`"}` {
		t.Errorf("JSON-escaped value: %q", out)
	}
	if out := Mask("abc is too short to mask"); out != "abc is too short to mask" {
		t.Errorf("a value under MinKnown was masked: %q", out)
	}
	if KnownCount() != 2 {
		t.Errorf("KnownCount = %d, want 2", KnownCount())
	}
}

func TestMaskPrefersTheLongerValueAndTheFirstName(t *testing.T) {
	learnTest(t, Known{"B_SHORT", "abcdef12"}, Known{"A_LONG", "abcdef1234"}, Known{"Z_SAME", "abcdef12"})
	if out := Mask("x abcdef1234 y abcdef12"); out != "x ‹secret:A_LONG› y ‹secret:B_SHORT›" {
		t.Errorf("Mask = %q", out)
	}
	// Learning again changes nothing, nor does a value's second name.
	Learn([]Known{{"A_AGAIN", "abcdef1234"}})
	if out := Mask("abcdef1234"); out != "‹secret:A_LONG›" {
		t.Errorf("relearnt: %q", out)
	}
}

func TestMaskWithNothingLearnt(t *testing.T) {
	ForgetAll()
	if Mask("anything") != "anything" {
		t.Fatal("changed with nothing learnt")
	}
	doc := []byte(`{"a":1}`)
	if out, changed := MaskJSON(doc); changed || string(out) != string(doc) {
		t.Fatal("MaskJSON changed with nothing learnt")
	}
	var st Stream
	if st.Push("ab")+st.Flush() != "ab" {
		t.Fatal("stream changed with nothing learnt")
	}
}

func TestMaskJSONKeepsTheDocumentValid(t *testing.T) {
	// A value spelling JSON's punctuation, as the document holds it raw
	// inside a string that was itself JSON.
	learnTest(t, Known{"WEIRD", `x","y":"z`})
	doc := []byte(`{"a":"x\",\"y\":\"z","b":"ok","n":12345678901234567890}`)
	out, changed := MaskJSON(doc)
	if !changed || !json.Valid(out) || strings.Contains(string(out), `x\",\"y`) {
		t.Fatalf("MaskJSON = %s, %v", out, changed)
	}
	if !strings.Contains(string(out), "12345678901234567890") {
		t.Errorf("a number lost precision: %s", out)
	}
	untouched := []byte(`{"a":"nothing"}`)
	if out, changed := MaskJSON(untouched); changed || string(out) != string(untouched) {
		t.Errorf("an unchanged document was rewritten: %s", out)
	}
}

func TestStreamMasksValuesSplitAcrossPieces(t *testing.T) {
	learnTest(t, Known{"STRIPE_KEY", stripe}, Known{"LONGER", stripe + "-and-more"}, Known{"OTHER", "zzzz-9999"})
	text := "first " + stripe + " then " + stripe + "-and-more, zzzz-9999 and " + base64.StdEncoding.EncodeToString([]byte(stripe)) + " end s3cr"
	want := Mask(text)
	// Every way of cutting the text in pieces of every size.
	for size := 1; size <= len(text); size++ {
		var st Stream
		var got strings.Builder
		for i := 0; i < len(text); i += size {
			out := st.Push(text[i:min(i+size, len(text))])
			if strings.Contains(got.String()+out, stripe) {
				t.Fatalf("size %d: a value was shown: %q", size, got.String()+out)
			}
			got.WriteString(out)
		}
		got.WriteString(st.Flush())
		if got.String() != want {
			t.Fatalf("size %d: %q, want %q", size, got.String(), want)
		}
	}
}

func TestStreamHoldsOnlyWhatCouldBecomeAValue(t *testing.T) {
	learnTest(t, Known{"STRIPE_KEY", stripe})
	var st Stream
	if out := st.Push("hello world"); out != "hello world" || st.Held() {
		t.Errorf("plain text held: %q", out)
	}
	if out := st.Push(" s3c"); out != " " || !st.Held() {
		t.Errorf("a value's start not held: %q", out)
	}
	if out := st.Push("ond"); out != "s3cond" || st.Held() {
		t.Errorf("held text that turned out plain: %q", out)
	}
}

func TestSecretsMasksKnownValuesAndKeepsTheirPlaceholders(t *testing.T) {
	learnTest(t, Known{"PLAIN_VALUE", "correct-horse-battery"})
	if out := Secrets("password=correct-horse-battery"); out != "password=‹secret:PLAIN_VALUE›" {
		t.Errorf("Secrets = %q", out)
	}
	if out := Named("api_key", "correct-horse-battery"); out != "‹secret:PLAIN_VALUE›" {
		t.Errorf("Named = %q", out)
	}
}

package secretstore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreWriteReadRevokeAndClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	st, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %o, want 0700", info.Mode().Perm())
	}

	p, exp, err := st.WriteFile("sec_1", "super-secret-value", 10*time.Minute)
	if err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if exp.Before(time.Now().UTC()) {
		t.Fatalf("expected future expiry, got %v", exp)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %o, want 0600", fi.Mode().Perm())
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "super-secret-value" {
		t.Fatalf("read file = %q, %v", string(got), err)
	}

	if n := st.Revoke("sec_1"); n != 1 {
		t.Fatalf("Revoke = %d, want 1", n)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("expected file removed after Revoke, err=%v", err)
	}

	files, _, err := st.WriteFiles("sec_2", map[string]string{"email": "a@b.com", "password": "pw"}, 10*time.Minute)
	if err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("len(files) = %d, want 2", len(files))
	}
	st.Close()
	for _, fp := range files {
		if _, err := os.Stat(fp); !os.IsNotExist(err) {
			t.Fatalf("expected file %s removed on Close", fp)
		}
	}
}

func TestStoreRefOneTimeConsumeAndBotScope(t *testing.T) {
	st, err := New(filepath.Join(t.TempDir(), "secrets"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close()

	ref, _, err := st.SaveRef("sec_ref", "assistant", "tok_12345", 5*time.Minute)
	if err != nil {
		t.Fatalf("SaveRef: %v", err)
	}
	if _, err := st.ConsumeRef(ref, "other-bot"); err != ErrRefMismatch {
		t.Fatalf("wrong bot err = %v, want ErrRefMismatch", err)
	}
	val, err := st.ConsumeRef(ref, "assistant")
	if err != nil || val != "tok_12345" {
		t.Fatalf("ConsumeRef = %q, %v", val, err)
	}
	if _, err := st.ConsumeRef(ref, "assistant"); err != ErrRefNotFound {
		t.Fatalf("second ConsumeRef err = %v, want ErrRefNotFound", err)
	}
}

func TestRedactWriterAcrossChunks(t *testing.T) {
	var buf bytes.Buffer
	rw := NewRedactWriter(&buf, []string{"my-top-secret-token"})
	chunks := []string{"prefix my-top-", "secret-to", "ken suffix\n"}
	for _, c := range chunks {
		if _, err := rw.Write([]byte(c)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if err := rw.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	want := "prefix [REDACTED] suffix\n"
	if buf.String() != want {
		t.Fatalf("redacted = %q, want %q", buf.String(), want)
	}
}

func TestOnePasswordMatchingAndExtraction(t *testing.T) {
	listJSON := `[
		{"id":"i1","title":"Acme Console","vault":{"name":"Work"},"additional_information":"alice@acme.com","urls":[{"href":"https://console.acme.com/login"}]},
		{"id":"i2","title":"Other","vault":{"name":"Personal"},"additional_information":"bob@other.io","urls":[{"href":"https://other.io"}]}
	]`
	matches := matchOPItemsJSON([]byte(listJSON), "console.acme.com")
	if len(matches) != 1 || matches[0].ItemID != "i1" || matches[0].Username != "alice@acme.com" {
		t.Fatalf("unexpected matches: %+v", matches)
	}

	itemJSON := `{
		"id":"i1",
		"title":"Acme Console",
		"fields":[
			{"id":"u","purpose":"USERNAME","label":"username","value":"alice@acme.com"},
			{"id":"p","purpose":"PASSWORD","label":"password","value":"hunter2"},
			{"id":"o","type":"OTP","label":"one-time password","totp":"654321"}
		]
	}`
	vals, err := extractOPFields([]byte(itemJSON), []FieldMapping{
		{Name: "email", Kind: "email", Secret: false},
		{Name: "password", Kind: "password", Secret: true},
	})
	if err != nil {
		t.Fatalf("extractOPFields: %v", err)
	}
	if vals["email"] != "alice@acme.com" || vals["password"] != "hunter2" {
		t.Fatalf("unexpected extracted values: %+v", vals)
	}
}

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
	tbFailIf(t, err != nil, "New: %v", err)
	info, err := os.Stat(dir)
	tbFailIf(t, err != nil, "stat dir: %v", err)
	tbLazyF(t, info.Mode().Perm() != 0o700, "dir perm = %o, want 0700", func() []any { return []any{info.Mode().Perm()} })
	p, exp, err := st.WriteFile("sec_1", "super-secret-value", 10*time.Minute)
	tbFailIf(t, err != nil, "WriteFile: %v", err)
	tbFailIf(t, exp.Before(time.Now().UTC()), "expected future expiry, got %v", exp)
	fi, err := os.Stat(p)
	tbFailIf(t, err != nil, "stat file: %v", err)
	tbLazyF(t, fi.Mode().Perm() != 0o600, "file perm = %o, want 0600", func() []any { return []any{fi.Mode().Perm()} })
	got, err := os.ReadFile(p)
	tbFailIf(t, err != nil || string(got) != "super-secret-value", "read file = %q, %v", string(got), err)
	tbGotEq(t, st.Revoke("sec_1"), 1, "Revoke = %d, want 1")
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("expected file removed after Revoke, err=%v", err)
	}
	files, _, err := st.WriteFiles("sec_2", map[string]string{"email": "a@b.com", "password": "pw"}, 10*time.Minute)
	tbFailIf(t, err != nil, "WriteFiles: %v", err)
	tbFailIf(t, len(files) != 2, "len(files) = %d, want 2", len(files))
	st.Close()
	for _, fp := range files {
		if _, err := os.Stat(fp); !os.IsNotExist(err) {
			t.Fatalf("expected file %s removed on Close", fp)
		}
	}
}
func TestStoreRefOneTimeConsumeAndBotScope(t *testing.T) {
	st, err := New(filepath.Join(t.TempDir(), "secrets"))
	tbFailIf(t, err != nil, "New: %v", err)
	defer st.Close()
	ref, _, err := st.SaveRef("sec_ref", "assistant", "tok_12345", 5*time.Minute)
	tbFailIf(t, err != nil, "SaveRef: %v", err)
	if _, err := st.ConsumeRef(ref, "other-bot"); err != ErrRefMismatch {
		t.Fatalf("wrong bot err = %v, want ErrRefMismatch", err)
	}
	val, err := st.ConsumeRef(ref, "assistant")
	tbFailIf(t, err != nil || val != "tok_12345", "ConsumeRef = %q, %v", val, err)
	if _, err := st.ConsumeRef(ref, "assistant"); err != ErrRefNotFound {
		t.Fatalf("second ConsumeRef err = %v, want ErrRefNotFound", err)
	}
}
func TestRedactWriterAcrossChunks(t *testing.T) {
	var buf bytes.Buffer
	rw, chunks := NewRedactWriter(&buf, []string{"my-top-secret-token"}), []string{"prefix my-top-", "secret-to", "ken suffix\n"}
	for _, c := range chunks {
		tbMustf(t, tbDrop1(rw.Write([]byte(c))), "Write: %v")
	}
	tbMustf(t, rw.Flush(), "Flush: %v")
	if want := "prefix [REDACTED] suffix\n"; buf.String() != want {
		t.Fatalf("redacted = %q, want %q", buf.String(), want)
	}
}
func TestOnePasswordMatchingAndExtraction(t *testing.T) {
	listJSON := `[
		{"id":"i1","title":"Acme Console","vault":{"name":"Work"},"additional_information":"alice@acme.com","urls":[{"href":"https://console.acme.com/login"}]},
		{"id":"i2","title":"Other","vault":{"name":"Personal"},"additional_information":"bob@other.io","urls":[{"href":"https://other.io"}]}
	]`
	matches := matchOPItemsJSON([]byte(listJSON), "console.acme.com")
	tbFailIf(t, len(matches) != 1 || matches[0].ItemID != "i1" || matches[0].Username != "alice@acme.com", "unexpected matches: %+v", matches)
	itemJSON := `{
		"id":"i1",
		"title":"Acme Console",
		"fields":[
			{"id":"u","purpose":"USERNAME","label":"username","value":"alice@acme.com"},
			{"id":"p","purpose":"PASSWORD","label":"password","value":"hunter2"},
			{"id":"o","type":"OTP","label":"one-time password","totp":"654321"}
		]
	}`
	vals := tbVal(extractOPFields([]byte(itemJSON), []FieldMapping{{Name: "email", Kind: "email", Secret: false}, {Name: "password", Kind: "password", Secret: true}}))(t, "extractOPFields: %v")
	tbFailIf(t, vals["email"] != "alice@acme.com" || vals["password"] != "hunter2", "unexpected extracted values: %+v", vals)
}

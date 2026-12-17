package secretstore

import (
	"bytes"
	"testing"
)

func TestKitAliasSmoke(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var buf bytes.Buffer
	rw := NewRedactWriter(&buf, []string{"super-secret-token"})
	if _, err := rw.Write([]byte("prefix super-secret-token suffix")); err != nil {
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "prefix "+RedactedPlaceholder+" suffix" {
		t.Fatalf("unexpected redacted output: %q", got)
	}
}

package desktop

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"runtime"
	"testing"
)

type parsedXAuthEntry struct {
	family uint16
	addr   string
	num    string
	name   string
	data   []byte
}

func parseXAuthEntries(t *testing.T, raw []byte) []parsedXAuthEntry {
	t.Helper()
	r := bytes.NewReader(raw)
	readStr := func() []byte {
		var n uint16
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			t.Fatalf("read length: %v", err)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			t.Fatalf("read bytes: %v", err)
		}
		return buf
	}
	var out []parsedXAuthEntry
	for r.Len() > 0 {
		var fam uint16
		if err := binary.Read(r, binary.BigEndian, &fam); err != nil {
			t.Fatalf("read family: %v", err)
		}
		addr := string(readStr())
		num := string(readStr())
		name := string(readStr())
		data := readStr()
		out = append(out, parsedXAuthEntry{
			family: fam,
			addr:   addr,
			num:    num,
			name:   name,
			data:   data,
		})
	}
	return out
}

func TestEncodeXAuthority(t *testing.T) {
	t.Parallel()
	cookie := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

	raw := encodeXAuthority("test-host", ":99.0", cookie)
	entries := parseXAuthEntries(t, raw)
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].family != xauthFamilyLocal || entries[0].addr != "test-host" || entries[0].num != "99" || entries[0].name != xauthProtoName || !bytes.Equal(entries[0].data, cookie) {
		t.Fatalf("unexpected local entry: %+v", entries[0])
	}
	if entries[1].family != xauthFamilyWild || entries[1].addr != "" || entries[1].num != "99" || entries[1].name != xauthProtoName || !bytes.Equal(entries[1].data, cookie) {
		t.Fatalf("unexpected wild entry: %+v", entries[1])
	}

	// Empty hostname emits only FamilyWild entry.
	rawNoHost := encodeXAuthority("", ":105", cookie)
	noHostEntries := parseXAuthEntries(t, rawNoHost)
	if len(noHostEntries) != 1 || noHostEntries[0].family != xauthFamilyWild || noHostEntries[0].num != "105" {
		t.Fatalf("unexpected empty-host entries: %+v", noHostEntries)
	}
}

func TestWriteXAuthorityFile(t *testing.T) {
	t.Parallel()

	if _, err := writeXAuthorityFile(""); err == nil {
		t.Fatal("expected error for empty display")
	}
	if _, err := writeXAuthorityFile(":"); err == nil {
		t.Fatal("expected error for bare colon display")
	}

	p1, err := writeXAuthorityFile(":99")
	if err != nil {
		t.Fatalf("writeXAuthorityFile(:99): %v", err)
	}
	defer os.Remove(p1)

	info, err := os.Stat(p1)
	if err != nil {
		t.Fatalf("stat %s: %v", p1, err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("xauth file mode = %o, want 0600", perm)
	}
	raw1, err := os.ReadFile(p1)
	if err != nil {
		t.Fatalf("read %s: %v", p1, err)
	}
	entries1 := parseXAuthEntries(t, raw1)
	if len(entries1) < 1 || len(entries1[0].data) != 16 {
		t.Fatalf("unexpected xauth entries: %+v", entries1)
	}

	p2, err := writeXAuthorityFile(":99")
	if err != nil {
		t.Fatalf("second writeXAuthorityFile: %v", err)
	}
	defer os.Remove(p2)
	raw2, err := os.ReadFile(p2)
	if err != nil {
		t.Fatalf("read %s: %v", p2, err)
	}
	entries2 := parseXAuthEntries(t, raw2)
	if bytes.Equal(entries1[0].data, entries2[0].data) {
		t.Fatal("expected distinct random cookies across calls")
	}
}

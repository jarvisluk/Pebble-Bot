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
	family          uint16
	addr, num, name string
	data            []byte
}

func parseXAuthEntries(t *testing.T, raw []byte) []parsedXAuthEntry {
	t.Helper()
	r := bytes.NewReader(raw)
	readStr := func() []byte {
		var n uint16
		tbMustf(t, binary.Read(r, binary.BigEndian, &n), "read length: %v")
		buf := make([]byte, n)
		tbMustf(t, tbDrop1(io.ReadFull(r, buf)), "read bytes: %v")
		return buf
	}
	var out []parsedXAuthEntry
	for r.Len() > 0 {
		var fam uint16
		tbMustf(t, binary.Read(r, binary.BigEndian, &fam), "read family: %v")
		addr, num, name, data := string(readStr()), string(readStr()), string(readStr()), readStr()
		out = append(out, parsedXAuthEntry{family: fam, addr: addr, num: num, name: name, data: data})
	}
	return out
}
func TestEncodeXAuthority(t *testing.T) {
	t.Parallel()
	cookie := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	raw := encodeXAuthority("test-host", ":99.0", cookie)
	entries := parseXAuthEntries(t, raw)
	tbFailIf(t, len(entries) != 2, "got %d entries, want 2", len(entries))
	tbFailIf(t, entries[0].family != xauthFamilyLocal || entries[0].addr != "test-host" || entries[0].num != "99" || entries[0].name != xauthProtoName || !bytes.Equal(entries[0].data, cookie), "unexpected local entry: %+v", entries[0])
	tbFailIf(t, entries[1].family != xauthFamilyWild || entries[1].addr != "" || entries[1].num != "99" || entries[1].name != xauthProtoName || !bytes.Equal(entries[1].data, cookie), "unexpected wild entry: %+v", entries[1])
	rawNoHost := encodeXAuthority("", ":105", cookie)
	noHostEntries := parseXAuthEntries(t, rawNoHost)
	tbFailIf(t, len(noHostEntries) != 1 || noHostEntries[0].family != xauthFamilyWild || noHostEntries[0].num != "105", "unexpected empty-host entries: %+v", noHostEntries)
}
func TestWriteXAuthorityFile(t *testing.T) {
	t.Parallel()
	tbFailNowIf(t, tbDrop1(writeXAuthorityFile("")) == nil, "expected error for empty display")
	tbFailNowIf(t, tbDrop1(writeXAuthorityFile(":")) == nil, "expected error for bare colon display")
	p1, err := writeXAuthorityFile(":99")
	tbFailIf(t, err != nil, "writeXAuthorityFile(:99): %v", err)
	defer os.Remove(p1)
	info, err := os.Stat(p1)
	tbFailIf(t, err != nil, "stat %s: %v", p1, err)
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("xauth file mode = %o, want 0600", perm)
	}
	raw1, err := os.ReadFile(p1)
	tbFailIf(t, err != nil, "read %s: %v", p1, err)
	entries1 := parseXAuthEntries(t, raw1)
	tbFailIf(t, len(entries1) < 1 || len(entries1[0].data) != 16, "unexpected xauth entries: %+v", entries1)
	p2, err := writeXAuthorityFile(":99")
	tbFailIf(t, err != nil, "second writeXAuthorityFile: %v", err)
	defer os.Remove(p2)
	raw2, err := os.ReadFile(p2)
	tbFailIf(t, err != nil, "read %s: %v", p2, err)
	entries2 := parseXAuthEntries(t, raw2)
	tbFailNowIf(t, bytes.Equal(entries1[0].data, entries2[0].data), "expected distinct random cookies across calls")
}

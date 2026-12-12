package desktop

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"os"
	"strings"
)

const (
	xauthFamilyLocal uint16 = 256
	xauthFamilyWild  uint16 = 65535
	xauthProtoName          = "MIT-MAGIC-COOKIE-1"
)

func encodeXAuthority(hostname, displayNum string, cookie []byte) []byte {
	num := strings.TrimPrefix(strings.TrimSpace(displayNum), ":")
	if dot := strings.IndexByte(num, '.'); dot >= 0 {
		num = num[:dot]
	}
	var buf bytes.Buffer
	writeEntry := func(family uint16, addr string) {
		_ = binary.Write(&buf, binary.BigEndian, family)
		_ = binary.Write(&buf, binary.BigEndian, uint16(len(addr)))
		buf.WriteString(addr)
		_ = binary.Write(&buf, binary.BigEndian, uint16(len(num)))
		buf.WriteString(num)
		_ = binary.Write(&buf, binary.BigEndian, uint16(len(xauthProtoName)))
		buf.WriteString(xauthProtoName)
		_ = binary.Write(&buf, binary.BigEndian, uint16(len(cookie)))
		buf.Write(cookie)
	}
	if h := strings.TrimSpace(hostname); h != "" {
		writeEntry(xauthFamilyLocal, h)
	}
	writeEntry(xauthFamilyWild, "")
	return buf.Bytes()
}

func writeXAuthorityFile(display string) (string, error) {
	num := strings.TrimPrefix(strings.TrimSpace(display), ":")
	if num == "" {
		return "", errors.New("invalid X11 display for xauthority")
	}
	cookie := make([]byte, 16)
	if _, err := rand.Read(cookie); err != nil {
		return "", err
	}
	host, _ := os.Hostname()
	data := encodeXAuthority(host, num, cookie)

	f, err := os.CreateTemp("", "pebble-xauth-*")
	if err != nil {
		return "", err
	}
	path := f.Name()
	cleanup := func(retErr error) (string, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", retErr
	}
	if err := f.Chmod(0o600); err != nil {
		return cleanup(err)
	}
	if _, err := f.Write(data); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

package syncer

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type errReader struct {
	data []byte
	err  error
	read bool
}

func (r *errReader) Read(p []byte) (int, error) {
	if !r.read && len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		if len(r.data) == 0 {
			r.read = true
			return n, r.err
		}
		return n, nil
	}
	return 0, r.err
}

func TestReadBoundedBody_ExactMatch(t *testing.T) {
	want := []byte("hello world")
	got, tooLarge, err := readBoundedBody(bytes.NewReader(want), int64(len(want)), 100)
	if err != nil || tooLarge || !bytes.Equal(got, want) {
		t.Fatalf("got=(%q, %v, %v), want=(%q, false, nil)", got, tooLarge, err, want)
	}
}

func TestReadBoundedBody_ContentLengthZero_Empty(t *testing.T) {
	got, tooLarge, err := readBoundedBody(bytes.NewReader(nil), 0, 100)
	if err != nil || tooLarge || len(got) != 0 {
		t.Fatalf("got=(%q, %v, %v), want=(\"\", false, nil)", got, tooLarge, err)
	}
}

func TestReadBoundedBody_ContentLengthZero_WithBody(t *testing.T) {
	want := []byte("unexpected-payload")
	got, tooLarge, err := readBoundedBody(bytes.NewReader(want), 0, 100)
	if err != nil || tooLarge || !bytes.Equal(got, want) {
		t.Fatalf("got=(%q, %v, %v), want=(%q, false, nil)", got, tooLarge, err, want)
	}
}

func TestReadBoundedBody_ContentLengthZero_ExceedsMax(t *testing.T) {
	_, tooLarge, err := readBoundedBody(bytes.NewReader([]byte("123456")), 0, 5)
	if err != nil || !tooLarge {
		t.Fatalf("got=(tooLarge=%v, err=%v), want=(true, nil)", tooLarge, err)
	}
}

func TestReadBoundedBody_UnderreportedContentLength_ExtraByteWithinMax(t *testing.T) {
	want := []byte("abcde")
	got, tooLarge, err := readBoundedBody(bytes.NewReader(want), 4, 10)
	if err != nil || tooLarge || !bytes.Equal(got, want) {
		t.Fatalf("got=(%q, %v, %v), want=(%q, false, nil)", got, tooLarge, err, want)
	}
}

func TestReadBoundedBody_UnderreportedContentLength_ExceedsMax(t *testing.T) {
	_, tooLarge, err := readBoundedBody(bytes.NewReader([]byte("123456")), 4, 5)
	if err != nil || !tooLarge {
		t.Fatalf("got=(tooLarge=%v, err=%v), want=(true, nil)", tooLarge, err)
	}
}

func TestReadBoundedBody_ContentLengthEqualsMax_ExtraByte(t *testing.T) {
	_, tooLarge, err := readBoundedBody(bytes.NewReader([]byte("123456")), 5, 5)
	if err != nil || !tooLarge {
		t.Fatalf("got=(tooLarge=%v, err=%v), want=(true, nil)", tooLarge, err)
	}
}

func TestReadBoundedBody_TruncatedStreamReturnsError(t *testing.T) {
	got, tooLarge, err := readBoundedBody(bytes.NewReader([]byte("abc")), 10, 100)
	if tooLarge {
		t.Fatalf("expected tooLarge=false")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF, got %v (data=%q)", err, got)
	}
}

func TestReadBoundedBody_EmptyStreamWithPositiveContentLengthReturnsError(t *testing.T) {
	_, tooLarge, err := readBoundedBody(bytes.NewReader(nil), 10, 100)
	if tooLarge {
		t.Fatalf("expected tooLarge=false")
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}
}

func TestReadBoundedBody_ReadErrorAfterContentLength(t *testing.T) {
	sentinel := errors.New("boom")
	r := &errReader{data: []byte("abcd"), err: sentinel}
	_, tooLarge, err := readBoundedBody(r, 4, 100)
	if tooLarge || !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got tooLarge=%v err=%v", tooLarge, err)
	}
}

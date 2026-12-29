package agent

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReadBoxSkipsGarbage(t *testing.T) {
	payload := []byte("test-payload")
	var box bytes.Buffer
	if err := binary.Write(&box, binary.BigEndian, uint32(8+len(payload))); err != nil {
		t.Fatal(err)
	}
	box.WriteString("mdat")
	box.Write(payload)

	input := append([]byte("Rga built version:1fc02d5 \n"), box.Bytes()...)
	typ, raw, err := readBox(bufio.NewReader(bytes.NewReader(input)))
	if err != nil {
		t.Fatalf("readBox: %v", err)
	}
	if typ != "mdat" {
		t.Fatalf("got type %q, want mdat", typ)
	}
	if !bytes.Equal(raw, box.Bytes()) {
		t.Fatalf("got raw box %x, want %x", raw, box.Bytes())
	}
}

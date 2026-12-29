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

func testBox(typ string, payload []byte) []byte {
	box := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(box[0:4], uint32(len(box)))
	copy(box[4:8], typ)
	copy(box[8:], payload)
	return box
}

func TestParseVideoTrackID(t *testing.T) {
	tkhd := make([]byte, 16)
	binary.BigEndian.PutUint32(tkhd[12:16], 3)
	hdlr := make([]byte, 12)
	copy(hdlr[8:12], "vide")
	trak := testBox("trak", append(
		testBox("tkhd", tkhd),
		testBox("mdia", testBox("hdlr", hdlr))...,
	))
	moovPayload := testBox("trak", trak[8:])
	if got := parseVideoTrackID(moovPayload); got != 3 {
		t.Fatalf("parseVideoTrackID = %d, want 3", got)
	}
}

func TestMoofHasTrack(t *testing.T) {
	tfhd := make([]byte, 8)
	binary.BigEndian.PutUint32(tfhd[4:8], 1)
	moof := testBox("moof", testBox("traf", testBox("tfhd", tfhd)))
	if !moofHasTrack(moof, 1) {
		t.Fatal("moofHasTrack(1) = false, want true")
	}
	if moofHasTrack(moof, 2) {
		t.Fatal("moofHasTrack(2) = true, want false")
	}
	if moofHasTrack(moof, 0) {
		t.Fatal("moofHasTrack(0) = true, want false")
	}
}

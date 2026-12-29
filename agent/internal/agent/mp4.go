package agent

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

type VideoMetadata struct {
	Source string `json:"source"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
	Codec  string `json:"codec"`
}

type AudioMetadata struct {
	Enabled    bool   `json:"enabled"`
	Source     string `json:"source,omitempty"`
	Codec      string `json:"codec,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
}

type StreamMetadata struct {
	Type      string        `json:"type"`
	Container string        `json:"container"`
	Mime      string        `json:"mime"`
	Video     VideoMetadata `json:"video"`
	Audio     AudioMetadata `json:"audio"`
}

type mp4Info struct {
	videoCodec string
	width      int
	height     int
}

const maxBoxSize = 64 * 1024 * 1024

func validBoxType(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

// readBox reads the next MP4 box, skipping non-MP4 bytes such as library
// banner output that occasionally leaks into the pipe on stdout.
func readBox(r *bufio.Reader) (string, []byte, error) {
	for {
		hdr, err := r.Peek(8)
		if err != nil {
			return "", nil, err
		}
		typ := string(hdr[4:8])
		size := uint64(binary.BigEndian.Uint32(hdr[0:4]))
		headerLen := 8
		valid := validBoxType(hdr[4:8])
		if valid && size == 1 {
			ext, err := r.Peek(16)
			if err != nil {
				return "", nil, err
			}
			size = binary.BigEndian.Uint64(ext[8:16])
			headerLen = 16
		}
		if valid && size >= uint64(headerLen) && size <= maxBoxSize {
			raw := make([]byte, int(size))
			if _, err := io.ReadFull(r, raw[:headerLen]); err != nil {
				return "", nil, err
			}
			if _, err := io.ReadFull(r, raw[headerLen:]); err != nil {
				return "", nil, err
			}
			return typ, raw, nil
		}
		if _, err := r.ReadByte(); err != nil {
			return "", nil, err
		}
	}
}

func iterBoxes(data []byte, fn func(typ string, payload []byte) error) error {
	off := 0
	for off+8 <= len(data) {
		size := uint64(binary.BigEndian.Uint32(data[off : off+4]))
		typ := string(data[off+4 : off+8])
		hdrLen := 8
		if size == 1 {
			if off+16 > len(data) {
				return errors.New("truncated extended MP4 box")
			}
			size = binary.BigEndian.Uint64(data[off+8 : off+16])
			hdrLen = 16
		}
		if size == 0 {
			size = uint64(len(data) - off)
		}
		if size < uint64(hdrLen) || off+int(size) > len(data) {
			return fmt.Errorf("truncated MP4 box %q", typ)
		}
		if err := fn(typ, data[off+hdrLen:off+int(size)]); err != nil {
			return err
		}
		off += int(size)
	}
	return nil
}

func parseMP4Info(init []byte, withAudio bool) (mp4Info, error) {
	var info mp4Info
	var moov []byte
	err := iterBoxes(init, func(typ string, payload []byte) error {
		if typ == "moov" {
			moov = payload
		}
		return nil
	})
	if err != nil {
		return info, err
	}
	if moov == nil {
		return info, errors.New("MP4 init segment has no moov box")
	}

	var foundAvcC bool
	var walk func(data []byte, depth int) error
	walk = func(data []byte, depth int) error {
		if depth > 8 {
			return nil
		}
		return iterBoxes(data, func(typ string, payload []byte) error {
			switch typ {
			case "trak", "mdia", "minf", "stbl", "moov":
				return walk(payload, depth+1)
			case "stsd":
				if len(payload) >= 8 {
					return walk(payload[8:], depth+1)
				}
			case "avc1", "avc3":
				if len(payload) >= 78 {
					if err := walk(payload[78:], depth+1); err != nil {
						return err
					}
					if info.width == 0 && len(payload) >= 78 {
						info.width = int(binary.BigEndian.Uint16(payload[24:26]))
						info.height = int(binary.BigEndian.Uint16(payload[26:28]))
					}
				}
			case "avcC":
				if len(payload) >= 4 {
					info.videoCodec = fmt.Sprintf("avc1.%02x%02x%02x", payload[1], payload[2], payload[3])
					foundAvcC = true
				}
			case "tkhd":
				if len(payload) >= 8 {
					w := binary.BigEndian.Uint32(payload[len(payload)-8 : len(payload)-4])
					h := binary.BigEndian.Uint32(payload[len(payload)-4:])
					if w>>16 > 0 && h>>16 > 0 {
						info.width = int(w >> 16)
						info.height = int(h >> 16)
					}
				}
			}
			return nil
		})
	}
	if err := walk(moov, 0); err != nil {
		return info, err
	}
	if !foundAvcC {
		return info, errors.New("MP4 init segment has no avcC/H.264 configuration")
	}
	if withAudio && !bytes.Contains(init, []byte("mp4a")) {
		return info, errors.New("MP4 init segment has no mp4a/AAC track")
	}
	return info, nil
}

func streamMP4(
	r io.Reader,
	cfg *Config,
	videoSource string,
	audioSource string,
	audioEnabled bool,
	onReady func(StreamMetadata, []byte),
	onFragment func([]byte),
) error {
	reader := bufio.NewReaderSize(r, 64*1024)
	var initBuf bytes.Buffer
	initDone := false
	var frag []byte
	for {
		typ, raw, err := readBox(reader)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		if !initDone {
			if typ == "moof" {
				info, err := parseMP4Info(initBuf.Bytes(), audioEnabled)
				if err != nil {
					return err
				}
				audioCodec := ""
				mime := fmt.Sprintf("video/mp4; codecs=%q", info.videoCodec)
				meta := StreamMetadata{
					Type:      "metadata",
					Container: "mp4",
					Mime:      mime,
					Video: VideoMetadata{
						Source: videoSource,
						Width:  info.width,
						Height: info.height,
						FPS:    cfg.FPS,
						Codec:  info.videoCodec,
					},
					Audio: AudioMetadata{
						Enabled: audioEnabled,
					},
				}
				if audioEnabled {
					audioCodec = "mp4a.40.2"
					meta.Mime = fmt.Sprintf("video/mp4; codecs=%q", info.videoCodec+", "+audioCodec)
					meta.Audio.Source = audioSource
					meta.Audio.Codec = audioCodec
					meta.Audio.SampleRate = 48000
					meta.Audio.Channels = 2
				}
				onReady(meta, initBuf.Bytes())
				initDone = true
				frag = append(frag, raw...)
				continue
			}
			initBuf.Write(raw)
			continue
		}

		switch typ {
		case "moof":
			if len(frag) > 0 {
				onFragment(frag)
				frag = nil
			}
			frag = append(frag, raw...)
		case "mdat":
			if len(frag) == 0 {
				continue
			}
			frag = append(frag, raw...)
			onFragment(frag)
			frag = nil
		}
	}
}

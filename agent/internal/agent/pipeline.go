package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PipelineCallbacks struct {
	OnReady    func(StreamMetadata, []byte)
	OnFragment func([]byte)
	OnError    func(error)
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.max == 0 {
		t.max = 16 * 1024
	}
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

func scaledBitrate(bitrate string) string {
	s := strings.TrimSpace(bitrate)
	if s == "" {
		return bitrate
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	num, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return bitrate
	}
	return fmt.Sprintf("%.0f%s", num*2, s[i:])
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func feedFrames(ctx context.Context, src FrameSource, w io.WriteCloser, fps int) error {
	defer w.Close()
	interval := time.Second / time.Duration(fps)
	next := time.Now()
	for {
		if ctx.Err() != nil {
			return nil
		}
		frame, err := src.NextFrame(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := writeAll(w, frame); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		next = next.Add(interval)
		delay := time.Until(next)
		if delay < 0 {
			next = time.Now()
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil
		}
	}
}

func runPipeline(parent context.Context, cfg *Config, cbs *PipelineCallbacks) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	audio, err := resolveAudio(cfg)
	if err != nil {
		return err
	}

	var frameSrc FrameSource
	var vinput []string
	var vfilter []string
	var rawVideoWallclock bool

	switch cfg.Source {
	case "wlroots":
		src, err := NewWaylandSource(cfg)
		if err != nil {
			return fmt.Errorf("capture setup: %w", err)
		}
		frameSrc = src
		rawVideoWallclock = true
		info := src.Info()
		vinput = []string{
			"-f", "rawvideo",
			"-pix_fmt", info.PixFmt,
			"-s", fmt.Sprintf("%dx%d", info.Width, info.Height),
		}
	case "kmsdrm":
		src, err := NewDRMSource(cfg)
		if err != nil {
			return fmt.Errorf("capture setup: %w", err)
		}
		frameSrc = src
		rawVideoWallclock = true
		info := src.Info()
		vinput = []string{
			"-probesize", "32",
			"-analyzeduration", "0",
			"-f", "rawvideo",
			"-pix_fmt", info.PixFmt,
			"-s", fmt.Sprintf("%dx%d", info.Width, info.Height),
		}
	case "test":
		w, h := 640, 480
		if cfg.Width > 0 && cfg.Height > 0 {
			w, h = cfg.Width, cfg.Height
		}
		vinput = []string{
			"-re",
			"-f", "lavfi",
			"-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=%d", w, h, cfg.FPS),
		}
	default:
		return fmt.Errorf("unsupported video source %q", cfg.Source)
	}
	if rawVideoWallclock {
		vinput = append(vinput, "-use_wallclock_as_timestamps", "1")
	}
	if frameSrc != nil {
		vinput = append(vinput, "-i", "pipe:0")
	}
	if cfg.Width > 0 && cfg.Height > 0 && cfg.Source != "test" {
		vfilter = append(vfilter, fmt.Sprintf("scale=%d:%d", cfg.Width, cfg.Height))
	}

	args := []string{"-hide_banner", "-loglevel", "warning", "-nostats"}
	args = append(args, vinput...)
	if audio.enabled {
		args = append(args, audio.inputArgs...)
	}
	args = append(args, "-map", "0:v:0")
	if audio.enabled {
		args = append(args, "-map", "1:a:0")
	}
	if len(vfilter) > 0 {
		args = append(args, "-vf", strings.Join(vfilter, ","))
	}

	args = append(args, "-c:v", cfg.Encoder)
	if cfg.Encoder == "libx264" {
		args = append(args,
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-profile:v", "baseline",
			"-level", "3.1",
			"-x264-params", "repeat-headers=1",
		)
	}
	gop := cfg.FPS / 2
	if gop < 1 {
		gop = 1
	}
	fragmentDuration := strconv.Itoa(1000000 / cfg.FPS)
	args = append(args,
		"-fps_mode", "passthrough",
		"-g", strconv.Itoa(gop),
		"-keyint_min", strconv.Itoa(gop),
		"-sc_threshold", "0",
		"-bf", "0",
		"-pix_fmt", "yuv420p",
		"-b:v", cfg.Bitrate,
		"-maxrate", cfg.Bitrate,
		"-bufsize", scaledBitrate(cfg.Bitrate),
	)
	if audio.enabled {
		args = append(args,
			"-c:a", "aac",
			"-b:a", cfg.AudioBitrate,
			"-ar", "48000",
			"-ac", "2",
			"-profile:a", "aac_low",
		)
	}
	args = append(args,
		"-flush_packets", "1",
		"-movflags", "empty_moov+default_base_moof+frag_keyframe",
		"-frag_duration", fragmentDuration,
		"-f", "mp4",
		"pipe:1",
	)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stderr := &tailBuffer{}

	var stdin io.WriteCloser
	if frameSrc != nil {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			_ = frameSrc.Close()
			return fmt.Errorf("ffmpeg stdin: %w", err)
		}
	}

	var audioReader, audioWriter *os.File
	if audio.enabled && audio.command != "" {
		audioReader, audioWriter, err = os.Pipe()
		if err != nil {
			_ = frameSrc.Close()
			return fmt.Errorf("audio pipe: %w", err)
		}
		cmd.ExtraFiles = []*os.File{audioReader}
	}

	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if stdin != nil {
			stdin.Close()
		}
		if audioReader != nil {
			audioReader.Close()
		}
		if audioWriter != nil {
			audioWriter.Close()
		}
		if frameSrc != nil {
			_ = frameSrc.Close()
		}
		return fmt.Errorf("ffmpeg stdout: %w", err)
	}

	if err := cmd.Start(); err != nil {
		if stdin != nil {
			stdin.Close()
		}
		if audioReader != nil {
			audioReader.Close()
		}
		if audioWriter != nil {
			audioWriter.Close()
		}
		if frameSrc != nil {
			_ = frameSrc.Close()
		}
		return fmt.Errorf("start ffmpeg: %w", err)
	}
	feedErrCh := make(chan error, 1)
	if stdin != nil {
		go func() {
			if err := feedFrames(ctx, frameSrc, stdin, cfg.FPS); err != nil {
				log.Printf("video feed: %v", err)
				feedErrCh <- err
				cancel()
			}
		}()
	}

	if audioReader != nil {
		_ = audioReader.Close()
		audioCmd := exec.CommandContext(ctx, "sh", "-c", audio.command)
		audioCmd.Stdout = audioWriter
		audioCmd.Stderr = stderr
		if err := audioCmd.Start(); err != nil {
			_ = audioWriter.Close()
			cancel()
		} else {
			_ = audioWriter.Close()
			go func() {
				if err := audioCmd.Wait(); err != nil && ctx.Err() == nil {
					log.Printf("audio capture command exited: %v", err)
				}
			}()
		}
	}

	streamErr := streamMP4(
		stdout,
		cfg,
		cfg.Source,
		audio.name,
		audio.enabled,
		cbs.OnReady,
		cbs.OnFragment,
	)
	if streamErr != nil {
		cancel()
	}
	if stdin != nil {
		_ = stdin.Close()
	}
	waitErr := cmd.Wait()
	if frameSrc != nil {
		_ = frameSrc.Close()
	}

	select {
	case err := <-feedErrCh:
		if err != nil {
			return fmt.Errorf("video capture: %w", err)
		}
	default:
	}
	if parent.Err() != nil {
		return nil
	}
	if streamErr != nil {
		if detail := stderr.String(); detail != "" {
			return fmt.Errorf("%w: %s", streamErr, detail)
		}
		return streamErr
	}
	if waitErr != nil {
		detail := stderr.String()
		if detail != "" {
			return fmt.Errorf("ffmpeg exited: %v: %s", waitErr, detail)
		}
		return fmt.Errorf("ffmpeg exited: %v", waitErr)
	}
	return nil
}

// startPipeline runs the media pipeline in the background and invokes the
// callbacks on its goroutine.
func startPipeline(ctx context.Context, cfg *Config, cbs *PipelineCallbacks, onExit func(error)) {
	go func() {
		err := runPipeline(ctx, cfg, cbs)
		if err != nil && errors.Is(err, context.Canceled) {
			err = nil
		}
		if err != nil && cbs.OnError != nil {
			cbs.OnError(err)
		}
		if onExit != nil {
			onExit(err)
		}
	}()
}

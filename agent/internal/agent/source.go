package agent

import (
	"context"
)

type FrameInfo struct {
	PixFmt string
	Width  int
	Height int
}

type FrameSource interface {
	Info() FrameInfo
	NextFrame(ctx context.Context) ([]byte, error)
	Close() error
}

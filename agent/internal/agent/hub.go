package agent

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type Outbound struct {
	typ  int
	data []byte
}

type Client struct {
	hub       *Hub
	conn      *websocket.Conn
	send      chan Outbound
	done      chan struct{}
	closeOnce sync.Once
	authed    bool
	streaming bool
}

type inboundMessage struct {
	Type   string  `json:"type"`
	PSK    string  `json:"psk,omitempty"`
	Name   string  `json:"name,omitempty"`
	Down   bool    `json:"down,omitempty"`
	Value  int     `json:"value,omitempty"`
	Action string  `json:"action,omitempty"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
}

type pipelineHandle struct {
	cancel  context.CancelFunc
	lastErr error
}

type Hub struct {
	cfg   *Config
	input *InputManager

	mu              sync.Mutex
	clients         map[*Client]bool
	pipeline        *pipelineHandle
	meta            *StreamMetadata
	init            []byte
	restartFailures int
}

const (
	maxPipelineRestarts  = 8
	pipelineRestartDelay = 500 * time.Millisecond
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 32 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

func NewHub(cfg *Config, input *InputManager) *Hub {
	return &Hub{
		cfg:     cfg,
		input:   input,
		clients: make(map[*Client]bool),
	}
}

func corsHeaders() http.Header {
	return http.Header{
		"Access-Control-Allow-Origin":  {"*"},
		"Access-Control-Allow-Methods": {"GET, OPTIONS"},
		"Access-Control-Allow-Headers": {"*"},
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, values := range corsHeaders() {
			w.Header()[key] = values
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.serveWS)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":       true,
			"agent":    "handbeam",
			"version":  Version,
			"protocol": ProtocolVersion,
		})
	})
	return withCORS(mux)
}

func writeJSONSync(conn *websocket.Conn, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, data)
}

func (h *Hub) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, corsHeaders())
	if err != nil {
		log.Printf("websocket upgrade: %v", err)
		return
	}
	conn.SetReadLimit(64 * 1024)
	client := &Client{
		hub:  h,
		conn: conn,
		send: make(chan Outbound, 128),
		done: make(chan struct{}),
	}
	defer client.close("connection closed")

	if err := writeJSONSync(conn, map[string]any{
		"type":         "hello",
		"protocol":     ProtocolVersion,
		"agent":        "handbeam",
		"version":      Version,
		"authRequired": true,
	}); err != nil {
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	mt, data, err := conn.ReadMessage()
	if err != nil {
		return
	}
	if mt != websocket.TextMessage {
		_ = writeJSONSync(conn, map[string]any{"type": "error", "message": "expected an auth message"})
		return
	}
	var authMsg inboundMessage
	if err := json.Unmarshal(data, &authMsg); err != nil || authMsg.Type != "auth" {
		_ = writeJSONSync(conn, map[string]any{"type": "error", "message": "authentication required"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(authMsg.PSK), []byte(h.cfg.PSK)) != 1 {
		_ = writeJSONSync(conn, map[string]any{"type": "error", "message": "invalid pre-shared key"})
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid pre-shared key"),
			time.Now().Add(2*time.Second))
		return
	}
	client.authed = true
	_ = conn.SetReadDeadline(time.Time{})

	h.mu.Lock()
	h.clients[client] = true
	h.mu.Unlock()

	if err := writeJSONSync(conn, map[string]any{
		"type":     "ready",
		"protocol": ProtocolVersion,
		"version":  Version,
		"video": map[string]any{
			"source": h.cfg.Source,
			"fps":    h.cfg.FPS,
		},
		"audio": map[string]any{
			"source": h.cfg.AudioSource,
		},
		"input": map[string]bool{
			"gamepad": h.input.GamepadAvailable(),
			"touch":   h.input.TouchAvailable(),
		},
	}); err != nil {
		return
	}

	go client.writeLoop()
	client.readLoop()
}

func (c *Client) enqueue(out Outbound) {
	select {
	case <-c.done:
		return
	default:
	}
	select {
	case c.send <- out:
	case <-c.done:
	default:
		log.Printf("client too slow; closing connection")
		go c.close("slow consumer")
	}
}

func (c *Client) enqueueJSON(value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	c.enqueue(Outbound{typ: websocket.TextMessage, data: data})
}

func (c *Client) enqueueBinary(data []byte) {
	c.enqueue(Outbound{typ: websocket.BinaryMessage, data: data})
}

func (c *Client) writeLoop() {
	for {
		select {
		case out := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(out.typ, out.data); err != nil {
				c.close("write failed")
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *Client) readLoop() {
	defer c.close("read loop ended")
	for {
		mt, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.TextMessage {
			continue
		}
		var msg inboundMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			c.enqueueJSON(map[string]any{"type": "error", "message": "invalid JSON message"})
			continue
		}
		c.hub.handleMessage(c, &msg)
	}
}

func (c *Client) close(reason string) {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
		c.hub.removeClient(c)
	})
}

func (h *Hub) removeClient(c *Client) {
	h.mu.Lock()
	_, present := h.clients[c]
	delete(h.clients, c)
	c.streaming = false
	stillStreaming := false
	for cl := range h.clients {
		if cl.streaming {
			stillStreaming = true
			break
		}
	}
	var stop *pipelineHandle
	if present && !stillStreaming && h.pipeline != nil {
		stop = h.pipeline
		h.pipeline = nil
		h.meta = nil
		h.init = nil
	}
	h.mu.Unlock()
	if !present {
		return
	}
	log.Printf("client disconnected (%s)", c.conn.RemoteAddr())
	h.input.ReleaseAll()
	if stop != nil {
		stop.cancel()
	}
}

func (h *Hub) handleMessage(c *Client, msg *inboundMessage) {
	switch msg.Type {
	case "ping":
		c.enqueueJSON(map[string]any{"type": "pong"})
	case "start":
		h.startStreaming(c)
	case "stop":
		h.stopStreaming(c)
	case "button":
		h.input.HandleButton(msg.Name, msg.Down)
	case "axis":
		h.input.HandleAxis(msg.Name, msg.Value)
	case "touch":
		h.input.HandleTouch(msg.Action, msg.X, msg.Y)
	case "release":
		h.input.ReleaseAll()
	default:
		c.enqueueJSON(map[string]any{"type": "error", "message": "unknown message type"})
	}
}

func (h *Hub) newPipelineLocked() (context.Context, *pipelineHandle) {
	ctx, cancel := context.WithCancel(context.Background())
	handle := &pipelineHandle{cancel: cancel}
	h.pipeline = handle
	h.meta = nil
	h.init = nil
	return ctx, handle
}

func (h *Hub) launchPipeline(ctx context.Context, handle *pipelineHandle) {
	cbs := &PipelineCallbacks{
		OnReady: func(meta StreamMetadata, init []byte) {
			h.onReady(handle, meta, init)
		},
		OnFragment: func(data []byte) {
			h.onFragment(handle, data)
		},
		OnError: func(err error) {
			h.onError(handle, err)
		},
	}
	startPipeline(ctx, h.cfg, cbs, func(err error) {
		h.onPipelineExit(handle, err)
	})
}

func (h *Hub) startStreaming(c *Client) {
	var cachedMeta *StreamMetadata
	var cachedInit []byte

	h.mu.Lock()
	c.streaming = true
	if h.pipeline == nil {
		h.restartFailures = 0
		ctx, handle := h.newPipelineLocked()
		h.mu.Unlock()
		h.launchPipeline(ctx, handle)
		return
	}
	if h.meta != nil && len(h.init) > 0 {
		cachedMeta = h.meta
		cachedInit = h.init
	}
	h.mu.Unlock()

	if cachedMeta != nil {
		c.enqueueJSON(*cachedMeta)
		c.enqueueBinary(cachedInit)
	}
}

func (h *Hub) stopStreaming(c *Client) {
	h.mu.Lock()
	c.streaming = false
	stillStreaming := false
	for cl := range h.clients {
		if cl.streaming {
			stillStreaming = true
			break
		}
	}
	var stop *pipelineHandle
	if !stillStreaming && h.pipeline != nil {
		stop = h.pipeline
		h.pipeline = nil
		h.meta = nil
		h.init = nil
	}
	h.mu.Unlock()
	if stop != nil {
		stop.cancel()
	}
}

func (h *Hub) onReady(handle *pipelineHandle, meta StreamMetadata, init []byte) {
	h.mu.Lock()
	if h.pipeline != handle {
		h.mu.Unlock()
		return
	}
	h.meta = &meta
	h.init = append([]byte(nil), init...)
	h.restartFailures = 0
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		if c.streaming {
			clients = append(clients, c)
		}
	}
	h.mu.Unlock()

	for _, c := range clients {
		c.enqueueJSON(meta)
		c.enqueueBinary(init)
	}
}

func (h *Hub) onFragment(handle *pipelineHandle, data []byte) {
	h.mu.Lock()
	if h.pipeline != handle {
		h.mu.Unlock()
		return
	}
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		if c.streaming {
			clients = append(clients, c)
		}
	}
	h.mu.Unlock()
	for _, c := range clients {
		c.enqueueBinary(data)
	}
}

func (h *Hub) onError(handle *pipelineHandle, err error) {
	h.mu.Lock()
	if h.pipeline == handle {
		handle.lastErr = err
	}
	h.mu.Unlock()
	log.Printf("stream error: %v", err)
}

func truncateError(err error) string {
	message := err.Error()
	if len(message) > 2000 {
		message = message[len(message)-2000:]
	}
	return message
}

func (h *Hub) onPipelineExit(handle *pipelineHandle, err error) {
	h.mu.Lock()
	if h.pipeline != handle {
		h.mu.Unlock()
		return
	}
	wasReady := h.meta != nil
	h.pipeline = nil
	h.meta = nil
	h.init = nil
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		if c.streaming {
			clients = append(clients, c)
		}
	}
	if len(clients) == 0 {
		h.mu.Unlock()
		if err != nil {
			log.Printf("stream stopped: %v", err)
		}
		return
	}
	if wasReady {
		h.restartFailures = 0
	} else {
		h.restartFailures++
	}
	if h.restartFailures >= maxPipelineRestarts {
		for _, c := range clients {
			c.streaming = false
		}
		lastErr := handle.lastErr
		if lastErr == nil {
			lastErr = err
		}
		h.restartFailures = 0
		h.mu.Unlock()
		if err != nil {
			log.Printf("stream stopped: %v", err)
		}
		for _, c := range clients {
			if lastErr != nil {
				c.enqueueJSON(map[string]any{"type": "error", "message": truncateError(lastErr)})
			} else {
				c.enqueueJSON(map[string]any{"type": "stream-stopped"})
			}
		}
		return
	}
	h.mu.Unlock()
	if err != nil {
		log.Printf("stream interrupted (%v); restarting", err)
	} else {
		log.Printf("stream interrupted; restarting")
	}
	go func() {
		time.Sleep(pipelineRestartDelay)
		h.mu.Lock()
		if h.pipeline != nil {
			h.mu.Unlock()
			return
		}
		stillStreaming := false
		for c := range h.clients {
			if c.streaming {
				stillStreaming = true
				break
			}
		}
		if !stillStreaming {
			h.mu.Unlock()
			return
		}
		ctx, handle := h.newPipelineLocked()
		h.mu.Unlock()
		h.launchPipeline(ctx, handle)
	}()
}

func (h *Hub) Close() {
	h.mu.Lock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	if h.pipeline != nil {
		h.pipeline.cancel()
		h.pipeline = nil
	}
	h.mu.Unlock()
	for _, c := range clients {
		c.close("server shutting down")
	}
}

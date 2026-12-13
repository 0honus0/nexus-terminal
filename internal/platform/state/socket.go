package state

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	maxQueuedBytes = 1 << 20
	commandLimit   = 4096
)

type client struct {
	socket     *websocket.Conn
	session    <-chan struct{}
	subscribed map[topic]bool
	out        chan delivery
	queued     atomic.Int64
	slow       chan struct{}
}

// 排队字节不足时仅保存快照的身份，旧版本不因慢连接而驻留。
// 写端取出时再编码，网络写入和大快照编码都不占用 Hub 的锁。
type delivery struct {
	data       []byte
	key        topic
	instanceID string
	revision   uint64
	oneShot    bool
}

func (c *client) enqueueSnapshot(s snapshot, frame []byte) {
	if frame != nil && int64(len(frame))+c.queued.Load() <= maxQueuedBytes {
		c.enqueue(delivery{data: frame})
		return
	}
	c.enqueue(delivery{key: s.Topic, instanceID: s.InstanceID, revision: s.Revision, oneShot: !c.subscribed[s.Topic]})
}

func (h *Hub) resolve(c *client, item delivery) []byte {
	if item.data != nil {
		c.queued.Add(-int64(len(item.data)))
		return item.data
	}
	h.mu.Lock()
	s, ok := h.topics[item.key]
	h.mu.Unlock()
	if !ok || s.InstanceID != item.instanceID {
		if item.oneShot {
			return unavailable(item.key)
		}
		return nil
	}
	// 订阅者已有后续快照排队。未订阅的单次 resync 仍需收到回应。
	if s.Revision != item.revision && !item.oneShot {
		return nil
	}
	frame, _ := json.Marshal(s)
	return frame
}

// 只在 Hub 锁内入队。慢连接单独断开，不阻塞发布者和其他浏览器。
func (c *client) enqueue(frame delivery) {
	select {
	case <-c.slow:
		return
	default:
	}
	if c.queued.Add(int64(len(frame.data))) <= maxQueuedBytes {
		select {
		case c.out <- frame:
			return
		default:
		}
	}
	close(c.slow)
}

func (h *Hub) connect(w http.ResponseWriter, r *http.Request) {
	origins := r.Header.Values("Origin")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || len(origins) > 1 ||
		len(origins) == 1 && origins[0] != "http://"+r.Host && origins[0] != "https://"+r.Host {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	h.handlers.Add(1)
	h.mu.Unlock()
	defer h.handlers.Done()

	// SessionDone 可能仍在等待数据库，关闭宿主时同步取消在途校验。
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	stop := context.AfterFunc(h.ctx, cancel)
	var session <-chan struct{}
	if h.SessionDone != nil {
		session = h.SessionDone(r.WithContext(ctx))
	}
	stop()
	err := ctx.Err()
	cancel()
	if err != nil || h.ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if session == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	select {
	case <-session:
		w.WriteHeader(http.StatusUnauthorized)
		return
	default:
	}

	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	socket.SetReadLimit(commandLimit)
	c := &client{
		socket: socket, session: session, subscribed: make(map[topic]bool),
		out: make(chan delivery, 64), slow: make(chan struct{}),
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	// 升级后 HTTP 已移交连接，改由宿主管理读写的取消与回收。
	readDone := make(chan bool, 1)
	go func() {
		defer close(readDone)
		readDone <- h.read(c)
	}()
	h.write(c, readDone)
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	socket.CloseNow()
	<-readDone
}

// 仅格式错误需要写端主动发起 1008 关闭握手。
func (h *Hub) read(c *client) bool {
	for {
		kind, data, err := c.socket.Read(h.ctx)
		if err != nil {
			return false
		}
		action, key, ok := parseCommand(data)
		if kind != websocket.MessageText || !ok {
			return true
		}
		h.command(c, action, key)
	}
}

func (h *Hub) write(c *client, readDone <-chan bool) {
	ctx := h.ctx
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		var data []byte
		select {
		case <-ctx.Done():
			return
		case invalid := <-readDone:
			if invalid {
				c.socket.Close(websocket.StatusPolicyViolation, "INVALID_MESSAGE")
			}
			return
		case <-c.slow:
			c.socket.Close(4002, "SLOW_CONSUMER")
			return
		case <-c.session:
			c.socket.Close(4001, "CONNECTION_EXPIRED")
			return
		case item := <-c.out:
			data = h.resolve(c, item)
			if data == nil {
				continue
			}
		case <-ping.C:
		}

		// 会话撤销与出队可能同时发生，发送前复核。
		select {
		case <-c.session:
			c.socket.Close(4001, "CONNECTION_EXPIRED")
			return
		default:
		}
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		if data == nil {
			err = c.socket.Ping(deadline)
		} else {
			err = c.socket.Write(deadline, websocket.MessageText, data)
		}
		cancel()
		if err != nil {
			return
		}
	}
}

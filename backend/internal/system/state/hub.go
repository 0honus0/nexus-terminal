// Package state 在已登录的浏览器连接间共享按主题划分的状态快照。
package state

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/google/uuid"
)

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func ValidTopicName(name string) bool { return validName.MatchString(name) }

type topic struct {
	PluginID string `json:"pluginId,omitempty"`
	Name     string `json:"name"`
}

type snapshot struct {
	Type       string          `json:"type"`
	Topic      topic           `json:"topic"`
	InstanceID string          `json:"instanceId"`
	Revision   uint64          `json:"revision"`
	State      json.RawMessage `json:"state"`
}

// 原始状态已超队列预算时，留到写端按需编码。
func (s snapshot) inline() []byte {
	if len(s.State) > maxQueuedBytes {
		return nil
	}
	frame, _ := json.Marshal(s)
	return frame
}

// Hub 在同一把锁内完成订阅和快照入队，网络收发不占用锁。
// SessionDone 返回会话失效时关闭的信号，升级后不再持有 HTTP 请求。
type Hub struct {
	sessions interface {
		SessionDone(*http.Request) <-chan struct{}
	}

	mu       sync.Mutex
	topics   map[topic]snapshot
	clients  map[*client]struct{}
	ctx      context.Context
	stop     context.CancelFunc
	closed   bool
	handlers sync.WaitGroup
}

func (*Hub) ID() string { return "system/state" }

func (h *Hub) Register(app *module.Context) error {
	if app == nil || app.WS == nil || app.Auth == nil {
		return errors.New("state: system sockets and sessions required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.ctx != nil {
		return errors.New("state: already registered")
	}
	h.sessions = app.Auth
	h.ctx, h.stop = context.WithCancel(context.Background())
	h.clients = make(map[*client]struct{})
	app.WS.Register("/state/ws", h.connect)
	return nil
}

// Publish 首次发布创建主题。同一份 JSON 状态不重复递增修订号。
func (h *Hub) Publish(pluginID, name string, value any) {
	data, err := json.Marshal(value)
	if err != nil || !ValidTopicName(name) || !utf8.ValidString(pluginID) {
		slog.Error("STATE_VALUE_INVALID")
		return
	}

	key := topic{pluginID, name}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if h.topics == nil {
		h.topics = make(map[topic]snapshot)
	}
	s, ok := h.topics[key]
	if !ok {
		s = snapshot{Type: "snapshot", Topic: key, InstanceID: uuid.NewString()}
	} else if bytes.Equal(data, s.State) {
		return
	} else {
		s.Revision++
	}
	s.State = data
	h.topics[key] = s
	var frame []byte
	for c := range h.clients {
		if c.subscribed[key] {
			if frame == nil {
				frame = s.inline()
			}
			c.enqueueSnapshot(s, frame)
		}
	}
}

// Revoke 撤回主题及订阅。再次发布时产生新的 instanceId。
func (h *Hub) Revoke(pluginID, name string) {
	key := topic{pluginID, name}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.topics, key)
	for c := range h.clients {
		if c.subscribed[key] {
			delete(c.subscribed, key)
			c.enqueue(delivery{data: unavailable(key)})
		}
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	if h.stop != nil {
		h.stop()
	}
	h.topics = nil
	h.mu.Unlock()
	h.handlers.Wait()
}

func unavailable(key topic) []byte {
	frame, _ := json.Marshal(struct {
		Type  string `json:"type"`
		Topic topic  `json:"topic"`
		Code  string `json:"code"`
	}{"unavailable", key, "STATE_TOPIC_UNAVAILABLE"})
	return frame
}

// 按字段原名解析，与浏览器的 strictObject 一致，拒绝额外字段和显式空 pluginId。
func parseCommand(data []byte) (string, topic, bool) {
	var fields map[string]json.RawMessage
	var action string
	var t map[string]string
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil || len(fields) != 2 ||
		json.Unmarshal(fields["type"], &action) != nil || json.Unmarshal(fields["topic"], &t) != nil {
		return "", topic{}, false
	}
	key := topic{t["pluginId"], t["name"]}
	valid := ValidTopicName(key.Name) && (len(t) == 1 || len(t) == 2 && key.PluginID != "")
	return action, key, valid && (action == "subscribe" || action == "unsubscribe" || action == "resync")
}

func (h *Hub) command(c *client, action string, key topic) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if action == "unsubscribe" {
		delete(c.subscribed, key)
		return
	}
	s, ok := h.topics[key]
	if !ok {
		c.enqueue(delivery{data: unavailable(key)})
		return
	}
	if action == "subscribe" {
		c.subscribed[key] = true
	}
	c.enqueueSnapshot(s, s.inline())
}

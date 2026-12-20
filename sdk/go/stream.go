package nexus

import (
	"encoding/binary"
	"encoding/json"
	"io"
)

func (s *storage) Binary(method string, data []byte) ([]byte, error) {
	switch method {
	case "stream.pull", "stream.push", "stream.pipe", "plugin.stream":
		if len(data) <= 4<<20 {
			return s.invoke(method, data, true)
		}
	}
	return nil, errStorage
}

func binaryCall(s Storage, method string, input []byte) ([]byte, error) {
	api, ok := s.(interface {
		Binary(string, []byte) ([]byte, error)
	})
	if !ok {
		return nil, errStorage
	}
	return api.Binary(method, input)
}

// RPCInput reads the current invocation's incoming bytes.
func RPCInput(s Storage) io.Reader { return &requestReader{host: s} }

// RPCOutput publishes one binary block alongside the normal RPC response.
func RPCOutput(s Storage, block []byte) error {
	_, err := binaryCall(s, "stream.push", block)
	return err
}

// StreamOptions supplies either a bounded block or the request's unread body.
// Forward routes the provider's block directly to the current response.
type StreamOptions struct {
	Block   []byte
	Request *Request
	Forward bool
}

func CallStream(s Storage, pluginID, method string, input any, options StreamOptions) (Response, []byte, error) {
	meta := map[string]any{"pluginId": pluginID, "method": method, "input": input, "forward": options.Forward}
	if req := options.Request; req != nil {
		if options.Block != nil || req.Body != nil {
			return Response{}, nil, errStorage
		}
		meta["upload"] = req.upload
	}
	head, err := json.Marshal(meta)
	if err != nil || 4+len(head)+len(options.Block) > 4<<20 {
		return Response{}, nil, errStorage
	}
	wire := make([]byte, 4, 4+len(head)+len(options.Block))
	binary.LittleEndian.PutUint32(wire, uint32(len(head)))
	wire = append(wire, head...)
	raw, err := binaryCall(s, "plugin.stream", append(wire, options.Block...))
	if err != nil {
		return Response{}, nil, err
	}
	if len(raw) < 4 {
		return Response{}, nil, errStorage
	}
	n := int(binary.LittleEndian.Uint32(raw))
	var reply Response
	if n < 1 || n > len(raw)-4 || json.Unmarshal(raw[4:4+n], &reply) != nil || reply.Status < 200 || reply.Status > 599 {
		return Response{}, nil, errStorage
	}
	return reply, raw[4+n:], nil
}

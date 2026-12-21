package nexus

/*
#cgo CFLAGS: -I${SRCDIR}/../native
#include "nexus.h"
#include <stdlib.h>
int nexus_invoke(const char *, const uint8_t *, size_t, nexus_buffer *);
void nexus_release(nexus_buffer);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unsafe"
)

//export nexusGoCall
func nexusGoCall(method *C.char, data *C.uint8_t, size C.size_t, out *C.nexus_buffer) (status C.int) {
	// No panic may escape across the C boundary.
	defer func() {
		if recover() != nil {
			status = -1
		}
	}()
	result := instance.dispatch(C.GoString(method), C.GoBytes(unsafe.Pointer(data), C.int(size)))
	if len(result) == 0 || len(result) > C.NEXUS_BUFFER_MAX {
		return -1
	}
	out.ptr = C.CBytes(result)
	out.len = C.size_t(len(result))
	return 0
}

type storage struct {
	mu     sync.Mutex
	closed bool
}

func (s *storage) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

var errStorage = errors.New("STORAGE_CALL_FAILED")

func (s *storage) Host(method string, input, output any) error {
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > C.NEXUS_BUFFER_MAX || method == "" || len(method) > C.NEXUS_METHOD_MAX || strings.ContainsRune(method, 0) {
		return errStorage
	}
	switch method {
	case "storage.set", "storage.commit", "references.set":
		if len(raw) > 1<<20 {
			return errStorage
		}
	}
	reply, err := s.invoke(method, raw, output != nil)
	if err != nil {
		return err
	}
	// Plugin decoders may make another callback on the same storage object.
	if output != nil && json.Unmarshal(reply, output) != nil {
		return errStorage
	}
	return nil
}

// Invoke synchronously from the goroutine that entered nexusGoCall. A worker
// goroutine cannot borrow its caller’s session. Hold the table through free.
func (s *storage) invoke(method string, raw []byte, readReply bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errStorage
	}
	name := C.CString(method)
	defer C.free(unsafe.Pointer(name))
	var result C.nexus_buffer
	rc := C.nexus_invoke(name, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(raw))), C.size_t(len(raw)), &result)
	if result.ptr == nil {
		return nil, errStorage
	}
	defer C.nexus_release(result)
	if rc != 0 || result.len > C.NEXUS_BUFFER_MAX {
		return nil, errStorage
	}
	if !readReply {
		return nil, nil
	}
	return C.GoBytes(result.ptr, C.int(result.len)), nil
}

//export nexusGoShutdown
func nexusGoShutdown() {
	instance.mu.Lock()
	shutdown := instance.shutdown
	instance.name, instance.version = "", ""
	instance.handle = nil
	instance.login, instance.ready = nil, nil
	instance.rpc = nil
	instance.socket = nil
	pending := instance.pending
	instance.pending = nil
	bodies := instance.bodies
	instance.bodies = nil
	instance.onTick = nil
	instance.onStop = nil
	instance.shutdown = nil
	instance.mu.Unlock()
	for _, call := range pending {
		func() { defer func() { _ = recover() }(); call.work.Close() }()
	}
	for _, body := range bodies {
		func() { defer func() { _ = recover() }(); _ = body.Close() }()
	}

	// The host keeps the image mapped. Even a panicking hook must not leave
	// the previous handlers reachable or unwind across the C boundary.
	if shutdown != nil {
		defer func() { _ = recover() }()
		shutdown()
	}
}

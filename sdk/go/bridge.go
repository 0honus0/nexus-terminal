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
	if err != nil || len(raw) > C.NEXUS_BUFFER_MAX || len(method) > C.NEXUS_METHOD_MAX || strings.ContainsRune(method, 0) {
		return errStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStorage
	}
	name := C.CString(method)
	defer C.free(unsafe.Pointer(name))
	var result C.nexus_buffer
	rc := C.nexus_invoke(name, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(raw))), C.size_t(len(raw)), &result)
	if result.ptr == nil {
		return errStorage
	}
	defer C.nexus_release(result)
	if rc != 0 || result.len > C.NEXUS_BUFFER_MAX {
		return errStorage
	}
	if output != nil && json.Unmarshal(C.GoBytes(result.ptr, C.int(result.len)), output) != nil {
		return errStorage
	}
	return nil
}

func (s *storage) Get(key string) (any, error) {
	var response struct {
		Value any `json:"value"`
	}
	err := s.Host("storage.get", map[string]string{"key": key}, &response)
	return response.Value, err
}

func (s *storage) Set(key string, value any) error {
	return s.Host("storage.set", map[string]any{"key": key, "value": value}, nil)
}

//export nexusGoShutdown
func nexusGoShutdown() {
	defer func() { _ = recover() }()
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.shutdown != nil {
		instance.shutdown()
	}
	instance.handle = nil
	instance.rpc = nil
	instance.socket = nil
	instance.stream = nil
	instance.onTick = nil
	instance.onStop = nil
	instance.shutdown = nil
}

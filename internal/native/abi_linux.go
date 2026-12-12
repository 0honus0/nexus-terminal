//go:build cgo && !android

package native

/*
#cgo LDFLAGS: -ldl
#cgo CFLAGS: -I${SRCDIR}/../../sdk/native
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>
#include "nexus.h"

#ifdef __GLIBC__
#define NEXUS_SUPPORTED 1
#else
#define NEXUS_SUPPORTED 0
#endif

extern int nexusHostCall(uintptr_t, char *, uint8_t *, size_t, nexus_buffer *);

static int host_call(void *ctx, const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
	if (!out) return -1;
	*out = (nexus_buffer){0};
	if (!method || !method[0] || strnlen(method, NEXUS_METHOD_MAX + 1) > NEXUS_METHOD_MAX ||
	    len > NEXUS_BUFFER_MAX || (!data && len)) return -1;
	return nexusHostCall((uintptr_t)ctx, (char *)method, (uint8_t *)data, len, out);
}

static void host_free(void *ptr, size_t len) {
	free(ptr);
}

static int open_plugin(const char *path, uintptr_t id, nexus_plugin_api *api) {
	void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	if (!handle) return 1;
	// Never dlclose, even on failure: a Go c-shared runtime may already
	// have installed threads and signal handlers in its constructors.
	int (*init)(const nexus_host_api *, nexus_plugin_api *) = dlsym(handle, "nexus_plugin_init");
	if (!init) return 2;
	const nexus_host_api host = {NEXUS_ABI_VERSION, (void *)id, host_call, host_free};
	if (init(&host, api) != 0) return 3;
	if (api->abi_version != NEXUS_ABI_VERSION) return 4;
	if (!api->call || !api->free_buffer) return 5;
	return 0;
}

static int call_plugin(nexus_plugin_api *api, const char *method, uint8_t *data, size_t len, nexus_buffer *out) {
	return api->call(method, data, len, out);
}

static void free_result(nexus_plugin_api *api, nexus_buffer out) {
	api->free_buffer(out.ptr, out.len);
}

static void stop_plugin(nexus_plugin_api *api) {
	if (api->shutdown) api->shutdown();
}
*/
import "C"

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

func Supported() bool { return C.NEXUS_SUPPORTED != 0 }

var (
	callbacks sync.Map // opaque integer -> *Library, never a Go pointer in C
	sequence  atomic.Uintptr
	errBuffer = errors.New("NATIVE_BUFFER_INVALID")
)

type Library struct {
	loader *Loader
	id     uintptr
	api    *C.nexus_plugin_api

	stop       sync.Once
	mu         sync.Mutex
	closing    bool
	calls      sync.WaitGroup
	callbackMu sync.RWMutex
	callback   func(string, []byte) ([]byte, error)
}

func (lib *Library) open(path string) (bool, error) {
	lib.id = sequence.Add(1)
	lib.api = new(C.nexus_plugin_api)
	callbacks.Store(lib.id, lib)
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	result := C.open_plugin(name, C.uintptr_t(lib.id), lib.api)
	if result == 0 {
		return true, nil
	}
	lib.detach()
	switch result {
	case 1:
		return false, errors.New("NATIVE_LOAD_FAILED")
	case 2:
		return true, errors.New("NATIVE_ENTRY_MISSING")
	case 3:
		return true, errors.New("NATIVE_INIT_FAILED")
	case 5: // Initialization succeeded and the ABI matches, but the table is incomplete.
		C.stop_plugin(lib.api)
	}
	return true, errors.New("NATIVE_ABI_INVALID")
}

// Call synchronously enters trusted plugin code. Cancellation cannot preempt
// native code. The call must return before the library may shut down.
func (lib *Library) Call(ctx context.Context, method string, input []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(method) == 0 || len(method) > C.NEXUS_METHOD_MAX || strings.IndexByte(method, 0) >= 0 || len(input) > C.NEXUS_BUFFER_MAX {
		return nil, errBuffer
	}
	lib.mu.Lock()
	if lib.closing {
		lib.mu.Unlock()
		return nil, errClosed
	}
	lib.calls.Add(1)
	lib.mu.Unlock()
	defer lib.calls.Done()

	name := C.CString(method)
	defer C.free(unsafe.Pointer(name))
	var out C.nexus_buffer
	rc := C.call_plugin(lib.api, name, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(input))), C.size_t(len(input)), &out)
	if out.ptr != nil {
		defer C.free_result(lib.api, out)
	}
	// Once admitted, deliver the completed response even if the request
	// was cancelled in native code. It can own handles needing cleanup.
	if rc != 0 {
		return nil, errors.New("NATIVE_CALL_FAILED")
	}
	if out.len > C.NEXUS_BUFFER_MAX || (out.ptr == nil && out.len != 0) {
		return nil, errBuffer
	}
	return C.GoBytes(out.ptr, C.int(out.len)), nil
}

// Close drains admitted calls (including result deallocation), blocks future
// callbacks, waits for existing callbacks, then shuts down exactly once.
func (lib *Library) Close() {
	lib.stop.Do(func() {
		lib.mu.Lock()
		lib.closing = true
		lib.mu.Unlock()
		lib.calls.Wait()
		lib.detach()
		C.stop_plugin(lib.api)
		lib.loader.pending.Store(true)
		lib.loader.active.Delete(lib)
	})
}

func (lib *Library) detach() {
	callbacks.Delete(lib.id)
	lib.callbackMu.Lock()
	lib.callback = nil
	lib.callbackMu.Unlock()
}

//export nexusHostCall
func nexusHostCall(id C.uintptr_t, method *C.char, data *C.uint8_t, size C.size_t, out *C.nexus_buffer) (rc C.int) {
	// A host callback can run on a thread created by a plugin, without an
	// enclosing Go HTTP handler. Never unwind a Go panic across the C ABI.
	defer func() {
		if recover() != nil {
			slog.Error("NATIVE_CALLBACK_FAILED")
			rc = -1
		}
	}()
	value, ok := callbacks.Load(uintptr(id))
	if !ok {
		return -1
	}
	lib := value.(*Library)
	lib.callbackMu.RLock()
	defer lib.callbackMu.RUnlock()
	if lib.callback == nil {
		return -1
	}
	result, err := lib.callback(C.GoString(method), C.GoBytes(unsafe.Pointer(data), C.int(size)))
	if err != nil || len(result) > C.NEXUS_BUFFER_MAX {
		return -1
	}
	if len(result) > 0 {
		out.ptr = C.CBytes(result)
		out.len = C.size_t(len(result))
	}
	return 0
}

//go:build cgo && !android

package native

/*
#cgo LDFLAGS: -ldl
#cgo CFLAGS: -D_GNU_SOURCE -I${SRCDIR}/../../../../sdk/native
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>
#include "nexus.h"

#ifdef __GLIBC__
#define NEXUS_SUPPORTED 1
#else
#define NEXUS_SUPPORTED 0
#endif

extern _Thread_local uintptr_t nexus_active_library;
extern int nexusHostCall(uintptr_t, char *, uint8_t *, size_t, nexus_buffer *);

static int host_call(void *ctx, const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
	if (!out) return -1;
	*out = (nexus_buffer){0};
	if (!ctx || (uintptr_t)ctx != nexus_active_library) return -1;
	if (!method || !method[0] || strnlen(method, NEXUS_METHOD_MAX + 1) > NEXUS_METHOD_MAX ||
	    len > NEXUS_BUFFER_MAX || (!data && len)) return -1;
	return nexusHostCall((uintptr_t)ctx, (char *)method, (uint8_t *)data, len, out);
}

static void host_free(void *ptr, size_t len) {
	free(ptr);
}

typedef struct {
	int (*init)(const nexus_host_api *, nexus_plugin_api *);
	int (*reset)(void);
} entry_points;

static int load_plugin(const char *path, entry_points *entry) {
	void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	if (!handle) return 1;
	// Never dlclose, even on failure: a Go c-shared runtime may already
	// have installed threads and signal handlers in its constructors.
	entry->init = dlsym(handle, "nexus_plugin_init");
	if (!entry->init) return 2;
	entry->reset = dlsym(handle, "nexus_plugin_reset");
	// dlsym also searches dependencies. Only the plugin can opt into reuse.
	Dl_info init_info, reset_info;
	if (entry->reset && (!dladdr(entry->init, &init_info) ||
	    !dladdr(entry->reset, &reset_info) || init_info.dli_fbase != reset_info.dli_fbase))
		entry->reset = NULL;
	return 0;
}

static int init_plugin(entry_points entry, uintptr_t id, nexus_plugin_api *api) {
	const nexus_host_api host = {NEXUS_ABI_VERSION, (void *)id, host_call, host_free};
	uintptr_t previous = nexus_active_library;
	nexus_active_library = id;
	int rc = entry.init(&host, api);
	nexus_active_library = previous;
	if (rc != 0) return 3;
	if (api->abi_version != NEXUS_ABI_VERSION) return 4;
	if (!api->call || !api->free_buffer) return 5;
	return 0;
}

static int call_plugin(uintptr_t id, nexus_plugin_api *api, const char *method, uint8_t *data, size_t len, nexus_buffer *out) {
	uintptr_t previous = nexus_active_library;
	nexus_active_library = id;
	int rc = api->call(method, data, len, out);
	nexus_active_library = previous;
	return rc;
}

static void free_result(nexus_plugin_api *api, nexus_buffer out) {
	api->free_buffer(out.ptr, out.len);
}

static int reset_plugin(entry_points entry, nexus_plugin_api *api) {
	return api->shutdown && entry.reset && entry.reset() == 0;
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

func Supported() bool { return C.NEXUS_SUPPORTED != 0 }

// Matches uses the ABI header compiled into this loader.
func Matches(os, arch, libc, abi string) bool {
	return Supported() && os == runtime.GOOS && arch == runtime.GOARCH && libc == "glibc" && abi == strconv.Itoa(C.NEXUS_ABI_VERSION)
}

var (
	callbacks sync.Map // opaque integer -> *Library, never a Go pointer in C
	sequence  atomic.Uintptr
	errBuffer = errors.New("NATIVE_BUFFER_INVALID")
)

// A mapped image owns only the entry points, never a previous host callback.
type image struct {
	digest string
	entry  C.entry_points
}

func (img *image) load(path string) (bool, error) {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	switch C.load_plugin(name, &img.entry) {
	case 0:
		return true, nil
	case 1:
		return false, errors.New("NATIVE_LOAD_FAILED")
	default:
		return true, errors.New("NATIVE_ENTRY_MISSING")
	}
}

type Library struct {
	image  *image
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

func (lib *Library) init() error {
	lib.id = sequence.Add(1)
	lib.api = new(C.nexus_plugin_api)
	callbacks.Store(lib.id, lib)
	result := C.init_plugin(lib.image.entry, C.uintptr_t(lib.id), lib.api)
	if result == 0 {
		return nil
	}
	lib.detach()
	switch result {
	case 3:
		return errors.New("NATIVE_INIT_FAILED")
	case 5: // Initialization succeeded and the ABI matches, but the table is incomplete.
		C.stop_plugin(lib.api)
	}
	return errors.New("NATIVE_ABI_INVALID")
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
	rc := C.call_plugin(C.uintptr_t(lib.id), lib.api, name, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(input))), C.size_t(len(input)), &out)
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
func (lib *Library) Close() { lib.close(true) }

// Discard shuts down an instance whose registration or stop failed. Its
// image must never be passed to a subsequent activation.
func (lib *Library) Discard() { lib.close(false) }

func (lib *Library) close(reuse bool) {
	lib.stop.Do(func() {
		lib.mu.Lock()
		lib.closing = true
		lib.mu.Unlock()
		lib.calls.Wait()
		lib.detach()
		C.stop_plugin(lib.api)
		if C.reset_plugin(lib.image.entry, lib.api) != 0 && reuse {
			lib.loader.put(lib.image)
		} else {
			lib.loader.retired.Store(true)
		}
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
	// Never unwind a Go panic across the C ABI.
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

//go:build cgo && !android

#include <stdint.h>

// cgo emits separate translation units for the host table and call trampolines.
// Share a single per-thread stack head. A worker starts with no active call.
_Thread_local uintptr_t nexus_active_library;

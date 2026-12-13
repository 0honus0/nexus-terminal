// Package host supplies a synchronous ABI callback for Go SDK tests.
package host

/*
#cgo CFLAGS: -I${SRCDIR}/../../../native
#include "nexus.h"
#include <stdlib.h>
#include <string.h>

static nexus_plugin_api plugin;

static int call(void *ctx, const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
    const char *reply = "{\"value\":42}";
    out->ptr = strdup(reply);
    out->len = strlen(reply);
    return out->ptr ? 0 : -1;
}

static void release(void *ptr, size_t len) { free(ptr); }

static int start(void) {
    const nexus_host_api host = {NEXUS_ABI_VERSION, NULL, call, release};
    return nexus_plugin_init(&host, &plugin);
}

static void stop(void) { plugin.shutdown(); }
*/
import "C"

func Start() bool { return C.start() == 0 }

func Stop() { C.stop() }

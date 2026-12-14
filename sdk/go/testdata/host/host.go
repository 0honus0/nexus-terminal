// Package host supplies a synchronous ABI callback for Go SDK tests.
package host

/*
#cgo CFLAGS: -I${SRCDIR}/../../../native
#include "nexus.h"
#include <stdlib.h>
#include <string.h>

static nexus_plugin_api plugin;
static int frees;
static char *reply;

static void set_reply(char *next) {
    free(reply);
    reply = next;
}

static int call(void *ctx, const char *method, const uint8_t *data, size_t len, nexus_buffer *out) {
    const char *body = reply ? reply : "{\"value\":42}";
    out->ptr = strdup(body);
    out->len = strlen(body);
    return out->ptr && strcmp(method, "test.error") ? 0 : -1;
}

static void release(void *ptr, size_t len) { frees++; free(ptr); }
static int released(void) { return frees; }

static int start(void) {
    const nexus_host_api host = {NEXUS_ABI_VERSION, NULL, call, release};
    return nexus_plugin_init(&host, &plugin);
}

static void stop(void) { plugin.shutdown(); set_reply(NULL); }
*/
import "C"

func Start() bool { return C.start() == 0 }

func Stop() { C.stop() }

func Released() int { return int(C.released()) }

func Reply(value string) { C.set_reply(C.CString(value)) }

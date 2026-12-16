#ifndef PEBBLE_CORE_H
#define PEBBLE_CORE_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/**
 * Starts the local loopback tunnel proxy for the given Pebble link
 * (schemes: http, https, tcp, mesh, tailscale, tailcat) or JSON race spec.
 *
 * Returns a heap-allocated UTF-8 JSON object with fields:
 *   "url" (loopback endpoint), "token" (optional), "matchedLink" (optional), or "error" on failure.
 *
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *BothubStartTunnel(const char *link, const char *token);

/**
 * Gracefully stops any active local tunnel proxy.
 */
void BothubStopTunnel(void);

/**
 * Starts the embedded Tailscale node (drop-in symbol parity with cmd/libbothub).
 * Returns structured JSON status/error. Caller MUST free with BothubFreeString().
 */
char *BothubTailscaleStart(
    const char *state_dir,
    const char *hostname,
    const char *control_url,
    const char *auth_key);

/**
 * Returns the embedded Tailscale status JSON.
 * Caller MUST free with BothubFreeString().
 */
char *BothubTailscaleStatus(int32_t include_peers);

/**
 * Logs out the embedded Tailscale node and returns status JSON.
 * Caller MUST free with BothubFreeString().
 */
char *BothubTailscaleLogout(void);

/**
 * Frees any UTF-8 string returned by Bothub* or PebbleCore* functions.
 * Safe to call with NULL.
 */
void BothubFreeString(char *s);

/**
 * Returns the semantic version string of pebble-core (e.g., "0.1.0").
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreVersion(void);

/**
 * Zero-copy C representation of the 36-byte Desktop v2 binary frame header.
 */
typedef struct PebbleDesktopV2HeaderC {
    uint8_t ver;
    uint8_t msg_type;
    uint8_t codec;
    uint8_t flags;
    uint16_t stream_epoch;
    uint16_t reserved;
    uint64_t pts_us;
    uint32_t seq;
    uint32_t payload_len;
    uint16_t width;
    uint16_t height;
    uint16_t logical_w;
    uint16_t logical_h;
    int16_t logical_x;
    int16_t logical_y;
} PebbleDesktopV2HeaderC;

/**
 * Parses only the 36-byte Desktop v2 header into *out_hdr with zero heap allocation.
 * Returns 0 on success, negative error code on failure.
 */
int32_t PebbleCoreParseDesktopV2Header(
    const uint8_t *data,
    size_t len,
    PebbleDesktopV2HeaderC *out_hdr);

/**
 * Decodes a Desktop v2 binary packet buffer and returns a JSON summary:
 *   {"ok":true,"header":{...},"codecName":"h264","payloadLen":...}
 * or on error:
 *   {"ok":false,"error":"..."}
 *
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreDecodeDesktopV2(const uint8_t *data, size_t len);

/**
 * Creates a new heap-allocated opaque ClientStoreHandle.
 * Caller MUST free with PebbleCoreStoreFree().
 */
void *PebbleCoreStoreNew(void);

/**
 * Applies a HubEventEnvelope JSON payload to the stateful ClientStoreHandle
 * without full-store JSON round-tripping.
 * Returns compact JSON:
 *   {"ok":true,"outcome":{...},"mutatedBotId":"...","needsResync":false}
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreStoreApplyEvent(void *handle, const char *event_json);

/**
 * Returns the full ClientStore JSON snapshot for the given handle.
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreStoreSnapshot(void *handle);

/**
 * Frees a ClientStoreHandle created by PebbleCoreStoreNew().
 * Safe to call with NULL.
 */
void PebbleCoreStoreFree(void *handle);

/**
 * Legacy stateless reducer: reduces a HubEventEnvelope JSON payload into a ClientStore JSON snapshot.
 * Pass NULL or "" for state_json to initialize a fresh ClientStore.
 *
 * Returns a JSON object:
 *   {"ok":true,"outcome":{"status":"applied"},"state":{...}}
 * or on error:
 *   {"ok":false,"error":"..."}
 *
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreReduceEventJson(const char *state_json, const char *event_json);

#ifdef __cplusplus
}
#endif

#endif /* PEBBLE_CORE_H */

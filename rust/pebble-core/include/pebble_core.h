#ifndef PEBBLE_CORE_H
#define PEBBLE_CORE_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/**
 * Starts the local loopback tunnel proxy for the given Pebble link
 * (schemes: http, https, tcp, mesh, tailscale, tailcat).
 *
 * Returns a heap-allocated UTF-8 JSON object with fields:
 *   "url" (loopback endpoint), "token" (optional), or "error" on failure.
 *
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *BothubStartTunnel(const char *link, const char *token);

/**
 * Gracefully stops any active local tunnel proxy.
 */
void BothubStopTunnel(void);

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
 * Decodes a Desktop v2 binary packet buffer and returns a JSON summary:
 *   {"ok":true,"header":{...},"codecName":"h264","payloadLen":...}
 * or on error:
 *   {"ok":false,"error":"..."}
 *
 * Caller MUST free the returned pointer with BothubFreeString().
 */
char *PebbleCoreDecodeDesktopV2(const uint8_t *data, size_t len);

/**
 * Reduces a HubEventEnvelope JSON payload into a ClientStore JSON snapshot.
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

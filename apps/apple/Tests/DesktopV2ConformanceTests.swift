import Foundation; @main
enum DesktopV2ConformanceTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func expectTrue(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { expectEqual(condition, true, label, file: file, line: line) }; private static func expectThrows(_ expectedError: DesktopV2ParseError? = nil, _ label: String, file: StaticString = #file, line: UInt = #line, _ block: () throws -> Void) { do { try block(); failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected throw, but succeeded\n", stderr) } catch let err as DesktopV2ParseError { if let expectedError { expectEqual(err, expectedError, label, file: file, line: line) } else { passed += 1 } } catch { if expectedError == nil { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(String(describing: expectedError))\n  actual:   \(error)\n", stderr) } } }
    private static func hexToData(_ hex: String) -> Data { let clean = hex.filter { !$0.isWhitespace }; precondition(clean.count % 2 == 0, "hex string must have even length"); var out = Data(capacity: clean.count / 2); var idx = clean.startIndex; while idx < clean.endIndex { let next = clean.index(idx, offsetBy: 2); let byte = UInt8(clean[idx..<next], radix: 16)!; out.append(byte); idx = next }; return out }; private static func dataToHex(_ data: Data) -> String { data.map { String(format: "%02x", $0) }.joined() }; private static func locateRepoRoot() -> URL? { var dir = URL(fileURLWithPath: FileManager.default.currentDirectoryPath, isDirectory: true); for _ in 0..<8 { if FileManager.default.fileExists(atPath: dir.appendingPathComponent("go.mod").path) { return dir }; let parent = dir.deletingLastPathComponent(); if parent.path == dir.path { break }; dir = parent }; return nil }; static func main() { runGoldenCodecConfigTests(); runHeaderAndFramingTests(); runNegativeRejectionTests(); runErrorMapperAndTargetResolverTests(); runStateMachineTests(); runMacScrollAccumulatorTests(); runTrackpadCursorMathTests(); runMacButtonAndMoveCoalescerTests(); runAdvancedProtocolTests(); runExternalFixtureTestsIfPresent(); print("DesktopV2ConformanceTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) } }
    private static func runGoldenCodecConfigTests() {
        let goldenHex =
            "02010102" +
            "00010000" +
            "00000000000f4240" +
            "00000001" +
            "00000032" +
            "07800438" +
            "07800438" +
            "00000000" +
            "0b" + "617663312e363430303238" +
            "0014" + "01640028ffe1000567640028ac01000468ce3880" +
            "02" +
            "07000567640028ac" +
            "08000468ce3880"
        let raw = hexToData(goldenHex); expectEqual(raw.count, 86, "golden CodecConfig total length == 86")
        do {
            let pkt = try DesktopV2Packet.parse(raw); expectEqual(pkt.header.ver, 0x02, "golden ver"); expectEqual(pkt.header.msgType, .codecConfig, "golden msgType"); expectEqual(pkt.header.codec, .h264, "golden codec"); expectEqual(pkt.header.flags, [.configChanged], "golden flags"); expectEqual(pkt.header.streamEpoch, 1, "golden streamEpoch"); expectEqual(pkt.header.reserved, 0, "golden reserved"); expectEqual(pkt.header.ptsUs, 1_000_000, "golden ptsUs"); expectEqual(pkt.header.seq, 1, "golden seq"); expectEqual(pkt.header.payloadLen, 50, "golden payloadLen"); expectEqual(pkt.header.width, 1920, "golden width"); expectEqual(pkt.header.height, 1080, "golden height"); expectEqual(pkt.header.logicalW, 1920, "golden logicalW"); expectEqual(pkt.header.logicalH, 1080, "golden logicalH"); expectEqual(pkt.header.logicalX, 0, "golden logicalX"); expectEqual(pkt.header.logicalY, 0, "golden logicalY")
            expectEqual(pkt.payload.count, 50, "golden payload count"); let cfg = try DesktopV2CodecConfig.parse(pkt.payload); expectEqual(cfg.codecStr, "avc1.640028", "golden codecStr"); expectEqual(dataToHex(cfg.description), "01640028ffe1000567640028ac01000468ce3880", "golden avcC description"); expectEqual(cfg.paramSets.count, 2, "golden paramSets count"); expectEqual(cfg.paramSets[0].nalType, 7, "golden SPS nalType"); expectEqual(dataToHex(cfg.paramSets[0].data), "67640028ac", "golden SPS bytes"); expectEqual(cfg.paramSets[1].nalType, 8, "golden PPS nalType"); expectEqual(dataToHex(cfg.paramSets[1].data), "68ce3880", "golden PPS bytes"); let reencodedPayload = cfg.encode(); expectEqual(reencodedPayload, pkt.payload, "golden CodecConfig payload round-trip"); let reencodedPacket = DesktopV2Packet(header: pkt.header, payload: reencodedPayload).encode(); expectEqual(dataToHex(reencodedPacket), goldenHex, "golden 86B packet round-trip")
        } catch { failed += 1; fputs("FAIL [golden CodecConfig parse] unexpected error: \(error)\n", stderr) }
    }
    private static func runHeaderAndFramingTests() {
        let avccPayload = hexToData("0000000565888421a0" + "00000003060501"); expectTrue(DesktopV2CodecConfig.validateAVCCAccessUnit(avccPayload), "valid 2-NALU AVCC payload"); let hdr = DesktopV2FrameHeader(ver: 0x02, msgType: .videoFrame, codec: .hevc, flags: [.key, .discontinuity, .idleHeartbeat], streamEpoch: 7, reserved: 0, ptsUs: 0x0001_0203_0405_0607, seq: 42, payloadLen: UInt32(avccPayload.count), width: 3024, height: 1964, logicalW: 1512, logicalH: 982, logicalX: -1920, logicalY: -1080); let encoded = DesktopV2Packet(header: hdr, payload: avccPayload).encode(); expectEqual(encoded.count, 36 + avccPayload.count, "HEVC packet size")
        do { let parsed = try DesktopV2Packet.parse(encoded); expectEqual(parsed.header, hdr, "signed negative logicalX/Y and flags round-trip"); expectEqual(parsed.payload, avccPayload, "HEVC payload preserved") } catch { failed += 1; fputs("FAIL [HEVC signed header parse] unexpected error: \(error)\n", stderr) }; var reservedNonZero = encoded; reservedNonZero[6] = 0xAB; reservedNonZero[7] = 0xCD; do { let parsed = try DesktopV2Packet.parse(reservedNonZero); expectEqual(parsed.header.reserved, 0xABCD, "reserved parsed for inspection"); var norm = parsed.header; norm.reserved = 0; expectEqual(DesktopV2Packet(header: norm, payload: parsed.payload).encode(), encoded, "encoder normalizes reserved when zeroed") } catch { failed += 1; fputs("FAIL [reserved forward-compat] unexpected error: \(error)\n", stderr) }; let jpegBytes = hexToData("ffd8ffe000104a464946ffd9"); let jpegHdr = DesktopV2FrameHeader(msgType: .stillJPEG, codec: .jpeg, flags: [.key, .remoteFallback], streamEpoch: 2, ptsUs: 2_500_000, seq: 9, payloadLen: UInt32(jpegBytes.count), width: 1280, height: 720, logicalW: 1280, logicalH: 720, logicalX: 100, logicalY: -50); let jpegEncoded = DesktopV2Packet(header: jpegHdr, payload: jpegBytes).encode()
        do { let parsed = try DesktopV2Packet.parse(jpegEncoded); expectEqual(parsed.header.msgType, .stillJPEG, "StillJPEG msgType"); expectEqual(parsed.header.codec, .jpeg, "StillJPEG codec"); expectEqual(parsed.header.flags, [.key, .remoteFallback], "StillJPEG flags"); expectEqual(parsed.header.logicalX, 100, "StillJPEG logicalX"); expectEqual(parsed.header.logicalY, -50, "StillJPEG logicalY"); expectEqual(parsed.payload, jpegBytes, "StillJPEG payload") } catch { failed += 1; fputs("FAIL [StillJPEG parse] unexpected error: \(error)\n", stderr) }; let prefixed = Data([0xAA, 0xBB, 0xCC]) + jpegEncoded; let slice = prefixed.dropFirst(3); expectTrue(slice.startIndex == 3, "slice has non-zero startIndex"); do { let parsed = try DesktopV2Packet.parse(slice); expectEqual(parsed.header, jpegHdr, "slice parse matches header") } catch { failed += 1; fputs("FAIL [slice parse] unexpected error: \(error)\n", stderr) }
    }
    private static func runNegativeRejectionTests() {
        expectThrows(.truncatedHeader(actual: 0), "reject empty packet") { _ = try DesktopV2Packet.parse(Data()) }; expectThrows(.truncatedHeader(actual: 35), "reject 35-byte truncated header") { _ = try DesktopV2Packet.parse(Data(repeating: 0x02, count: 35)) }; var badVer = Data(repeating: 0, count: 36); badVer[0] = 0x01; badVer[1] = 0x02; badVer[2] = 0x01; expectThrows(.unsupportedVersion(0x01), "reject ver=0x01") { _ = try DesktopV2Packet.parse(badVer) }; var badMsgType = Data(repeating: 0, count: 36); badMsgType[0] = 0x02; badMsgType[1] = 0x99; badMsgType[2] = 0x01; expectThrows(.unknownMsgType(0x99), "reject unknown msgType") { _ = try DesktopV2Packet.parse(badMsgType) }; var badCodec = Data(repeating: 0, count: 36); badCodec[0] = 0x02; badCodec[1] = 0x02; badCodec[2] = 0x04; expectThrows(.unknownCodec(0x04), "reject unknown codec") { _ = try DesktopV2Packet.parse(badCodec) }
        var shortHdr = DesktopV2FrameHeader(msgType: .videoFrame, codec: .h264, flags: [.key], streamEpoch: 1, ptsUs: 1, seq: 1, payloadLen: 10, width: 1920, height: 1080, logicalW: 1920, logicalH: 1080, logicalX: 0, logicalY: 0).encode(); shortHdr.append(Data(repeating: 0x11, count: 4)); expectThrows(.payloadLengthMismatch(expected: 10, actual: 4), "reject truncated payload") { _ = try DesktopV2Packet.parse(shortHdr) }
        expectThrows(.malformedCodecConfig, "reject truncated CodecConfig") { _ = try DesktopV2CodecConfig.parse(hexToData("0b617663")) }; expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(Data()), false, "reject empty AVCC"); expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(hexToData("00000000")), false, "reject zero-length NALU"); expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(hexToData("00000005aabb")), false, "reject truncated NALU")
    }
    private static func runErrorMapperAndTargetResolverTests() {
        let expected14: [(String, String)] = [("screen_recording_denied", "deskScreenRecordingDenied"), ("accessibility_denied", "deskAccessibilityDenied"), ("capture_stalled", "deskCaptureStalled"), ("capture_interrupted", "deskCaptureInterrupted"), ("stream_timeout", "deskStreamTimeout"), ("decoder_failed", "deskDecoderFailed"), ("target_offline", "deskTargetOffline"), ("input_disabled", "deskInputDisabled"), ("input_overloaded", "deskInputOverloaded"), ("too_many_viewers", "deskTooManyViewers"), ("unsupported_slot", "deskUnsupportedSlot"), ("peer_view_disabled", "deskPeerViewDisabled"), ("peer_control_disabled", "deskPeerControlDisabled"), ("self_control_blocked", "deskSelfControlBlocked"), ("ffmpeg_missing", "deskFFmpegMissing"), ("display_asleep", "deskDisplayAsleep"), ("screen_locked", "deskScreenLocked"), ("permission_denied", "deskPermissionDenied"), ("no_display", "deskNoDisplay")]
        expectEqual(DesktopV2ErrorMapper.allErrorCodes.count, 19, "all 19 error codes defined"); for (code, key) in expected14 { expectEqual(DesktopV2ErrorMapper.i18nKey(for: code), key, "error code mapping: \(code)") }; expectTrue(DesktopTargetResolver.isLocal(target: "", selfHostId: "mac-1"), "empty target is local"); expectTrue(DesktopTargetResolver.isLocal(target: "local", selfHostId: "mac-1"), "local is local"); expectTrue(DesktopTargetResolver.isLocal(target: "virtual:1", selfHostId: "mac-1"), "virtual:1 is local"); expectTrue(DesktopTargetResolver.isLocal(target: "local:virtual:2", selfHostId: "mac-1"), "local:virtual:2 is local"); expectTrue(DesktopTargetResolver.isLocal(target: "host:mac-1", selfHostId: "mac-1"), "host:<selfHostId> is local"); expectTrue(DesktopTargetResolver.isLocal(target: "host:mac-1:virtual:1", selfHostId: "mac-1"), "host:<selfHostId>:virtual:1 is local")
        expectEqual(DesktopTargetResolver.isLocal(target: "host:mac-2", selfHostId: "mac-1"), false, "peer host is remote"); expectEqual(DesktopTargetResolver.isLocal(target: "node:mini", selfHostId: "mac-1"), false, "node target is remote"); let explicitRemote = [DesktopTargetDescriptor(id: "host:mac-1", canonicalId: "host:mac-1", local: false)]; expectEqual(DesktopTargetResolver.isLocal(target: "host:mac-1", targets: explicitRemote, selfHostId: "mac-1"), false, "explicit target descriptor local=false takes precedence"); expectTrue(DesktopTargetResolver.isVirtual("virtual:1"), "virtual:1 is virtual"); expectTrue(DesktopTargetResolver.isVirtual("host:mac-1:virtual:2"), "host virtual slot is virtual"); expectEqual(DesktopTargetResolver.isVirtual("local"), false, "local is physical"); expectTrue(DesktopTargetResolver.isLoopbackURL("http://127.0.0.1:3789"), "127.0.0.1 is loopback"); expectTrue(DesktopTargetResolver.isLoopbackURL("http://localhost:3789"), "localhost is loopback"); expectEqual(DesktopTargetResolver.isLoopbackURL("http://192.168.1.50:3789"), false, "LAN IP is not loopback")
        expectTrue(DesktopTargetResolver.isSelfControl(target: "local", selfHostId: "mac-1", canHostLocalDesktop: true, managedLocal: true), "macOS local managed desktop is selfControl"); expectEqual(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "mac-1", canHostLocalDesktop: false, managedLocal: false, baseURL: "http://127.0.0.1:3789" ), false, "iOS client viewing local desktop is not selfControl"); expectEqual(DesktopTargetResolver.isSelfControl(target: "virtual:1", selfHostId: "mac-1", canHostLocalDesktop: true, managedLocal: true), false, "virtual screen slot is never selfControl")
        expectTrue(DesktopTargetResolver.isSelfControl( target: "node-macbook", selfHostId: "mac-mini", canHostLocalDesktop: true, managedLocal: false, baseURL: "http://100.64.0.2:3789", localClientNodeId: "node-macbook" ), "macOS remote mode targeting own node is selfControl"); expectTrue(DesktopTargetResolver.isSelfControl( target: "host:macbook-pro", selfHostId: "mac-mini", canHostLocalDesktop: true, managedLocal: false, baseURL: "http://100.64.0.2:3789", localClientHostId: "macbook-pro" ), "macOS remote mode targeting own peer host is selfControl"); expectEqual(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "mac-mini", canHostLocalDesktop: true, managedLocal: false, managedRemote: true, baseURL: "http://100.64.0.2:3789", localClientHostId: "macbook-pro", localClientNodeId: "node-macbook" ), false, "macOS remote mode targeting remote hub local screen is not selfControl")
        expectEqual(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "predator", canHostLocalDesktop: true, clientSameHost: nil, managedLocal: false, managedRemote: true, baseURL: "http://127.0.0.1:3790", localClientHostId: "macbook-pro", localClientNodeId: "node-macbook" ), false, "macOS remote proxy (127.0.0.1:3790) targeting remote hub local screen must not be selfControl"); expectEqual(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "", canHostLocalDesktop: true, clientSameHost: nil, managedLocal: false, managedRemote: true, baseURL: "http://127.0.0.1:3790" ), false, "macOS managedRemote with loopback proxy URL and no hostId metadata must not be selfControl")
        expectEqual(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "mac-mini", canHostLocalDesktop: true, clientSameHost: nil, managedLocal: false, managedRemote: false, baseURL: "http://127.0.0.1:3789", localClientHostId: "macbook-pro" ), false, "macOS SSH tunnel to different host must not be selfControl when hostIds differ"); expectTrue(DesktopTargetResolver.isSelfControl( target: "local", selfHostId: "macbook-pro", canHostLocalDesktop: true, clientSameHost: nil, managedLocal: false, managedRemote: true, baseURL: "http://127.0.0.1:3790", localClientHostId: "macbook-pro" ), "macOS remote mode pointing back at own hostId is still selfControl"); expectEqual(DesktopTargetResolver.isSelfControl( target: "", targets: [DesktopTargetDescriptor(id: "local", canonicalId: "host:predator", local: true, selfControl: false)], selfHostId: "predator", canHostLocalDesktop: true, clientSameHost: nil, managedLocal: false, managedRemote: false, baseURL: "http://127.0.0.1:3790" ), false, "empty target matches local descriptor explicit selfControl=false")
    }
    private static func runStateMachineTests() {
        expectEqual(DesktopSessionTiming.wsConnectTimeoutMs, 2_500, "WS_CONNECT_TIMEOUT = 2500ms"); expectEqual(DesktopSessionTiming.wsConnectTimeoutCellularMs, 3_500, "WS_CONNECT_TIMEOUT_CELLULAR = 3500ms"); expectEqual(DesktopSessionTiming.firstFrameWatchdogMs, 3_000, "FIRST_FRAME_WATCHDOG = 3000ms"); expectEqual(DesktopSessionTiming.pingIntervalMs, 5_000, "PING_INTERVAL = 5000ms"); expectEqual(DesktopSessionTiming.pongTimeoutMs, 15_000, "PONG_TIMEOUT = 15000ms"); expectEqual(DesktopSessionTiming.reconnectBackoffMs, [500, 1_000, 2_000, 4_000, 8_000], "RECONNECT_BACKOFF"); expectEqual(DesktopSessionTiming.streamingResetMs, 10_000, "STREAMING_RESET = 10000ms"); expectEqual(DesktopSessionTiming.framePollTimeoutMs, 2_500, "FRAME_POLL_TIMEOUT = 2500ms"); expectEqual(DesktopSessionTiming.framePollErrorThreshold, 2, "FRAME_POLL_ERROR_THRESHOLD = 2"); expectEqual(DesktopSessionTiming.maxInitialTierRetries, 0, "MAX_INITIAL_TIER_RETRIES = 0"); expectEqual(DesktopSessionState.allCases.count, 9, "exactly 9 FSM states"); expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: 0.0), 500, "backoff[0] center"); expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: -1.0), 400, "backoff[0] -20%"); expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: 1.0), 600, "backoff[0] +20%")
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 4, jitterUnit: 0.0), 8_000, "backoff[4] center"); expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 99, jitterUnit: 0.0), 8_000, "backoff clamps at 8000ms"); let v2LocalCaps = DesktopSessionCapabilities(supportsV2: true, supportsV2HEVC: true, supportsV1H264: true, supportsV1HEVC: true, isLocalTarget: true, clientHWHEVC: true); expectEqual(v2LocalCaps.buildTierLadder(), [.v2HEVC, .v2H264, .v2JPEG, .degradedPolling], "v2 local HEVC ladder"); var fsm = DesktopSessionFSM(); expectEqual(fsm.state, .disconnected, "initial state is disconnected"); var effects = fsm.handle(.open(capabilities: v2LocalCaps)); let a1 = fsm.attemptId; expectEqual(fsm.state, .connecting, "open -> connecting"); expectEqual(fsm.currentTier, .v2HEVC, "starts on v2-hevc"); expectTrue(effects.contains(.startVideoWS(attemptId: a1, tier: .v2HEVC, connectTimeoutMs: 2_500)), "starts WS with 2.5s timeout"); let staleEffects = fsm.handle(.wsConnectTimeout(attemptId: a1 - 1)); expectEqual(staleEffects, [], "stale attemptId ignored"); expectEqual(fsm.state, .connecting, "state unchanged on stale attemptId"); effects = fsm.handle(.wsOpened(attemptId: a1)); expectEqual(fsm.state, .waitingFirstFrame, "wsOpened -> waitingFirstFrame"); expectEqual(effects, [.startFirstFrameWatchdog(attemptId: a1, timeoutMs: 3_000)], "3s first-frame watchdog started"); _ = fsm.handle(.firstFrameTimeout(attemptId: a1)); let a2 = fsm.attemptId
        expectEqual(fsm.state, .connecting, "firstFrameTimeout -> connecting next tier"); expectEqual(fsm.currentTier, .v2H264, "stepped down to v2-h264"); expectTrue(a2 > a1, "attemptId incremented on tier step-down"); _ = fsm.handle(.wsOpened(attemptId: a2)); _ = fsm.handle(.decoderFailed(attemptId: a2, message: "VT failed")); let a3 = fsm.attemptId; expectEqual(fsm.state, .connecting, "decoderFailed -> connecting next tier"); expectEqual(fsm.currentTier, .v2JPEG, "stepped down to v2-jpeg"); _ = fsm.handle(.wsOpened(attemptId: a3)); effects = fsm.handle(.firstFrameTimeout(attemptId: a3)); let a4 = fsm.attemptId; expectEqual(fsm.state, .degradedPolling, "v2-jpeg firstFrameTimeout -> degradedPolling"); expectTrue(effects.contains(.startPolling(attemptId: a4)), "starts polling"); _ = fsm.handle(.pollError(attemptId: a4, code: "", message: "timeout 1")); expectEqual(fsm.state, .degradedPolling, "1 poll error stays polling"); _ = fsm.handle(.pollError(attemptId: a4, code: "", message: "timeout 2")); expectEqual(fsm.state, .error, "2 consecutive poll errors -> error"); _ = fsm.handle(.switchCompat); expectEqual(fsm.state, .degradedPolling, "error switchCompat -> degradedPolling"); _ = fsm.handle(.pollError(attemptId: fsm.attemptId, code: "screen_recording_denied", message: "denied")); expectEqual(fsm.state, .blockedPermission, "screen_recording_denied -> blockedPermission")
        var fastFailFsm = DesktopSessionFSM(); _ = fastFailFsm.handle(.open(capabilities: v2LocalCaps)); _ = fastFailFsm.handle(.wsConnectTimeout(attemptId: fastFailFsm.attemptId)); expectEqual(fastFailFsm.state, .error, "initial wsConnectTimeout short-circuits to error"); _ = fastFailFsm.handle(.manualRetry(capabilities: v2LocalCaps)); _ = fastFailFsm.handle(.wsFailed(attemptId: fastFailFsm.attemptId, code: "http_403", message: "forbidden")); expectEqual(fastFailFsm.state, .error, "http_403 short-circuits to error"); _ = fastFailFsm.handle(.manualRetry(capabilities: v2LocalCaps)); _ = fastFailFsm.handle(.wsFailed(attemptId: fastFailFsm.attemptId, code: "permission_denied", message: "denied")); expectEqual(fastFailFsm.state, .blockedPermission, "permission_denied short-circuits to blockedPermission")
        for unavailableCode in ["screen_locked", "display_asleep"] {
            expectTrue(DesktopV2ErrorMapper.isTerminalTargetError(unavailableCode), "\(unavailableCode) is terminal target error")
            var uFsm = DesktopSessionFSM()
            _ = uFsm.handle(.open(capabilities: v2LocalCaps))
            _ = uFsm.handle(.serverError(attemptId: uFsm.attemptId, code: unavailableCode, message: unavailableCode, retryable: true))
            expectEqual(uFsm.state, .error, "\(unavailableCode) serverError stops immediately without retry")
            expectEqual(uFsm.lastErrorCode, unavailableCode, "\(unavailableCode) preserved")
            _ = uFsm.handle(.switchCompat)
            _ = uFsm.handle(.pollError(attemptId: uFsm.attemptId, code: unavailableCode, message: unavailableCode))
            expectEqual(uFsm.state, .error, "\(unavailableCode) pollError stops immediately without retry")
        }
        expectEqual(fsm.lastErrorCode, "screen_recording_denied", "records screen_recording_denied"); _ = fsm.handle(.permissionGranted(capabilities: v2LocalCaps)); expectEqual(fsm.state, .connecting, "permissionGranted -> connecting"); let s1 = fsm.attemptId; _ = fsm.handle(.wsOpened(attemptId: s1)); _ = fsm.handle(.firstFrameRendered(attemptId: s1, nowMs: 1_000)); expectEqual(fsm.state, .streaming, "firstFrameRendered -> streaming"); _ = fsm.handle(.pause); expectEqual(fsm.state, .paused, "pause -> paused"); _ = fsm.handle(.resume); expectEqual(fsm.state, .connecting, "resume -> connecting"); let s2 = fsm.attemptId; _ = fsm.handle(.wsOpened(attemptId: s2)); _ = fsm.handle(.firstFrameRendered(attemptId: s2, nowMs: 2_000)); expectEqual(fsm.state, .streaming, "resumed -> streaming"); let d1 = fsm.handle(.decoderFailed(attemptId: s2, message: "e1")); expectEqual(fsm.state, .streaming, "1st decode failure stays streaming")
        expectEqual(d1, [.requestKeyframe], "1st decode failure requests keyframe"); _ = fsm.handle(.decoderFailed(attemptId: s2, message: "e2")); expectEqual(fsm.state, .streaming, "2nd decode failure stays streaming"); let d3 = fsm.handle(.decoderFailed(attemptId: s2, message: "e3"), jitterUnit: 0.0); expectEqual(fsm.state, .reconnecting, "3rd decode failure -> reconnecting"); expectTrue(d3.contains(.scheduleReconnect(attemptId: fsm.attemptId, delayMs: 500)), "1st reconnect delay 500ms"); let r1 = fsm.attemptId; _ = fsm.handle(.reconnectTimerFired(attemptId: r1)); _ = fsm.handle(.wsOpened(attemptId: r1)); _ = fsm.handle(.firstFrameRendered(attemptId: r1, nowMs: 5_000)); expectEqual(fsm.state, .streaming, "reconnected -> streaming"); let pf = fsm.handle(.probeFailed(attemptId: r1, nowMs: 16_000)); expectEqual(fsm.state, .reconnecting, "probeFailed -> immediate reconnecting"); expectTrue(pf.contains(.startVideoWS(attemptId: fsm.attemptId, tier: .v2HEVC, connectTimeoutMs: DesktopSessionTiming.wsConnectTimeoutMs)), "probeFailed starts WS immediately without backoff"); let r1b = fsm.attemptId; _ = fsm.handle(.wsOpened(attemptId: r1b)); _ = fsm.handle(.firstFrameRendered(attemptId: r1b, nowMs: 16_100)); expectEqual(fsm.state, .streaming, "immediate probe reconnect -> streaming"); _ = fsm.handle(.pongTimeout(attemptId: r1b, nowMs: 27_000), jitterUnit: 0.0); expectEqual(fsm.state, .reconnecting, "pongTimeout -> reconnecting"); expectEqual(fsm.totalReconnectAttempts, 0, "10s streaming reset backoff counter"); for _ in 0..<2 { let rid = fsm.attemptId; _ = fsm.handle(.reconnectTimerFired(attemptId: rid)); _ = fsm.handle(.wsConnectTimeout(attemptId: rid), jitterUnit: 0.0); expectEqual(fsm.state, .reconnecting, "stays reconnecting before 3rd fail") }
        let r3 = fsm.attemptId; _ = fsm.handle(.reconnectTimerFired(attemptId: r3)); _ = fsm.handle(.wsConnectTimeout(attemptId: r3), jitterUnit: 0.0); expectEqual(fsm.state, .connecting, "3rd reconnect fail steps down to connecting next tier"); expectEqual(fsm.currentTier, .v2H264, "stepped down to v2-h264 after 3 reconnect failures"); expectEqual(fsm.totalReconnectAttempts, 3, "totalReconnectAttempts == 3"); let v1Caps = DesktopSessionCapabilities(supportsV2: false, supportsV2HEVC: false, supportsV1H264: true, supportsV1HEVC: true, isLocalTarget: true, clientHWHEVC: true); expectEqual(v1Caps.buildTierLadder(), [.v1HEVC, .v1H264, .degradedPolling], "v1 compatibility ladder"); let v2RemoteCaps = DesktopSessionCapabilities(supportsV2: true, supportsV2HEVC: true, supportsV1H264: true, supportsV1HEVC: true, isLocalTarget: false, clientHWHEVC: true); expectEqual(v2RemoteCaps.buildTierLadder(), [.v2JPEG, .degradedPolling], "v2 remote starts directly on v2-jpeg"); let v2PeerVideoCaps = DesktopSessionCapabilities(supportsV2: true, supportsV2HEVC: true, supportsV1H264: true, supportsV1HEVC: true, isLocalTarget: false, clientHWHEVC: true, supportsV2RemoteVideo: true); expectEqual(v2PeerVideoCaps.buildTierLadder(), [.v2HEVC, .v2H264, .v2JPEG, .degradedPolling], "v2 peer remote video uses hevc/h264")
    }
    private static func runExternalFixtureTestsIfPresent() {
        guard let root = locateRepoRoot() else { return }; let dir = root.appendingPathComponent("testdata/desktop_v2", isDirectory: true); guard FileManager.default.fileExists(atPath: dir.path) else { return }; let framingURL = dir.appendingPathComponent("framing_vectors.json")
        if let raw = try? Data(contentsOf: framingURL), let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any] {
            let validList = (rootObj["validFrames"] as? [[String: Any]]) ?? (rootObj["valid"] as? [[String: Any]]) ?? []
            for vec in validList {
                let name = (vec["name"] as? String) ?? "fixture"; guard let hex = vec["hex"] as? String else { continue }; let bytes = hexToData(hex)
                do { let pkt = try DesktopV2Packet.parse(bytes); if let hdrObj = vec["header"] as? [String: Any] { if let expType = (hdrObj["msgType"] as? NSNumber)?.uint8Value { expectEqual(pkt.header.msgType.rawValue, expType, "fixture[\(name)] msgType") }; if let expCodec = (hdrObj["codec"] as? NSNumber)?.uint8Value { expectEqual(pkt.header.codec.rawValue, expCodec, "fixture[\(name)] codec") }; if let expX = (hdrObj["logicalX"] as? NSNumber)?.int16Value { expectEqual(pkt.header.logicalX, expX, "fixture[\(name)] logicalX") }; if let expY = (hdrObj["logicalY"] as? NSNumber)?.int16Value { expectEqual(pkt.header.logicalY, expY, "fixture[\(name)] logicalY") } }; if pkt.header.msgType == .codecConfig { let cfg = try DesktopV2CodecConfig.parse(pkt.payload); if let ccObj = vec["codecConfig"] as? [String: Any], let expStr = ccObj["codecStr"] as? String { expectEqual(cfg.codecStr, expStr, "fixture[\(name)] codecStr") }; expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip") } else if pkt.header.msgType == .videoFrame { expectTrue(DesktopV2CodecConfig.validateAVCCAccessUnit(pkt.payload), "fixture[\(name)] AVCC valid"); expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip") } else if pkt.header.msgType == .stillJPEG { expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip") } } catch { failed += 1; fputs("FAIL [fixture \(name)] unexpected error: \(error)\n", stderr) }
            }
            let fwdList = (rootObj["forwardCompatFrames"] as? [[String: Any]]) ?? []; for vec in fwdList { let name = (vec["name"] as? String) ?? "fwd"; guard let hex = vec["hex"] as? String else { continue }; do { let pkt = try DesktopV2Packet.parse(hexToData(hex)); if let normHex = vec["normalizedEncodeHex"] as? String { var norm = pkt.header; norm.reserved = 0; expectEqual(dataToHex(DesktopV2Packet(header: norm, payload: pkt.payload).encode()), normHex.lowercased(), "fixture[\(name)] normalized encode") } } catch { failed += 1; fputs("FAIL [fixture \(name)] unexpected error: \(error)\n", stderr) } }; let invalidList = (rootObj["invalidFrames"] as? [[String: Any]]) ?? (rootObj["invalid"] as? [[String: Any]]) ?? []; for vec in invalidList { let name = (vec["name"] as? String) ?? "invalid"; guard let hex = vec["hex"] as? String else { continue }; let bytes = hexToData(hex); expectThrows(nil, "fixture[\(name)] rejected") { let pkt = try DesktopV2Packet.parse(bytes); guard pkt.header.width > 0 && pkt.header.height > 0 else { throw DesktopV2ParseError.invalidDimensions }; guard Int(pkt.header.payloadLength) == bytes.count - DesktopV2Wire.headerSize else { throw DesktopV2ParseError.payloadLengthMismatch(expected: Int(pkt.header.payloadLength), actual: bytes.count - DesktopV2Wire.headerSize) }; switch pkt.header.msgType { case .codecConfig, .videoFrame: guard pkt.header.codec == .h264 || pkt.header.codec == .hevc else { throw DesktopV2ParseError.codecMismatch(msgType: pkt.header.msgType, codec: pkt.header.codec) }; case .stillJPEG: guard pkt.header.codec == .jpeg else { throw DesktopV2ParseError.codecMismatch(msgType: pkt.header.msgType, codec: pkt.header.codec) } }; if pkt.header.msgType == .codecConfig { _ = try DesktopV2CodecConfig.parse(pkt.payload) } else if pkt.header.msgType == .videoFrame { if !DesktopV2CodecConfig.validateAVCCAccessUnit(pkt.payload) { throw DesktopV2ParseError.malformedCodecConfig } } } }
        }
        let controlURL = dir.appendingPathComponent("control_vectors.json"); if let raw = try? Data(contentsOf: controlURL), let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any], let errList = rootObj["errorCodes"] as? [[String: Any]] { for item in errList { guard let code = item["code"] as? String, let key = item["i18nKey"] as? String else { continue }; expectEqual(DesktopV2ErrorMapper.i18nKey(for: code), key, "control fixture error code \(code)") } }; let fsmURL = dir.appendingPathComponent("state_machine_vectors.json")
        if let raw = try? Data(contentsOf: fsmURL), let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any] {
            if let consts = rootObj["constants"] as? [String: Any] { if let v = (consts["wsConnectTimeoutMs"] as? NSNumber)?.intValue { expectEqual(DesktopSessionTiming.wsConnectTimeoutMs, v, "fsm fixture wsConnectTimeoutMs") }; if let v = (consts["firstFrameWatchdogMs"] as? NSNumber)?.intValue { expectEqual(DesktopSessionTiming.firstFrameWatchdogMs, v, "fsm fixture firstFrameWatchdogMs") }; if let v = (consts["pingIntervalMs"] as? NSNumber)?.intValue { expectEqual(DesktopSessionTiming.pingIntervalMs, v, "fsm fixture pingIntervalMs") }; if let v = (consts["pongTimeoutMs"] as? NSNumber)?.intValue { expectEqual(DesktopSessionTiming.pongTimeoutMs, v, "fsm fixture pongTimeoutMs") }; if let v = (consts["framePollTimeoutMs"] as? NSNumber)?.intValue { expectTrue(DesktopSessionTiming.framePollTimeoutMs <= v, "fsm fixture framePollTimeoutMs <= \(v)") } }
            if let cases = rootObj["localTargetCases"] as? [[String: Any]] {
                for c in cases {
                    let name = (c["name"] as? String) ?? "local_case"; let target = (c["target"] as? String) ?? ""; let selfHostId = (c["selfHostId"] as? String) ?? ""; let targetLocalFlag = (c["targetLocalFlag"] as? Bool) ?? false; let expectedLocal = (c["expectedLocal"] as? Bool) ?? false; let descriptors = targetLocalFlag
                        ? [DesktopTargetDescriptor(id: target, canonicalId: target, local: true)]
                        : []
                    expectEqual(DesktopTargetResolver.isLocal(target: target, targets: descriptors, selfHostId: selfHostId), expectedLocal, "fsm fixture localTargetCase[\(name)]")
                }
            }
        }
    }
    private static func runMacScrollAccumulatorTests() {
        var acc = DesktopMacScrollAccumulator()
        let down = acc.consume(scrollingDeltaX: -4.0, scrollingDeltaY: -12.0, hasPreciseDeltas: true)
        expectEqual(down?.dx, 4, "precise scrollingDeltaX negative (swipe left -> scroll right) maps to positive dx")
        expectEqual(down?.dy, 12, "precise scrollingDeltaY negative (swipe up -> scroll down) maps to positive dy")
        let up = acc.consume(scrollingDeltaX: 6.0, scrollingDeltaY: 15.0, hasPreciseDeltas: true)
        expectEqual(up?.dx, -6, "precise scrollingDeltaX positive (swipe right -> scroll left) maps to negative dx")
        expectEqual(up?.dy, -15, "precise scrollingDeltaY positive (swipe down -> scroll up) maps to negative dy")
        let sub1 = acc.consume(scrollingDeltaX: 0, scrollingDeltaY: -0.4, hasPreciseDeltas: true)
        expectTrue(sub1 == nil, "sub-pixel delta below 1px is buffered instead of dropped")
        let sub2 = acc.consume(scrollingDeltaX: 0, scrollingDeltaY: -0.4, hasPreciseDeltas: true)
        expectTrue(sub2 == nil, "accumulated 0.8px remains buffered")
        let sub3 = acc.consume(scrollingDeltaX: 0, scrollingDeltaY: -0.4, hasPreciseDeltas: true)
        expectEqual(sub3?.dy, 1, "accumulated 1.2px emits +1px step and preserves remainder")
        acc.reset()
        let afterReset = acc.consume(scrollingDeltaX: 0, scrollingDeltaY: -0.9, hasPreciseDeltas: true)
        expectTrue(afterReset == nil, "reset clears buffered fractional remainder")
        acc.reset()
        let wheelDown = acc.consume(scrollingDeltaX: 0, scrollingDeltaY: -1.0, hasPreciseDeltas: false)
        expectEqual(wheelDown?.dy, 16, "discrete mouse wheel line down (-1) scales to +16px")
        let wheelUp = acc.consume(scrollingDeltaX: 1.0, scrollingDeltaY: 2.0, hasPreciseDeltas: false)
        expectEqual(wheelUp?.dx, -16, "discrete horizontal line (+1) scales to -16px")
        expectEqual(wheelUp?.dy, -32, "discrete mouse wheel line up (+2) scales to -32px")
        let nonFinite = acc.consume(scrollingDeltaX: .nan, scrollingDeltaY: .infinity, hasPreciseDeltas: true)
        expectTrue(nonFinite == nil, "non-finite scroll deltas are ignored")
    }
    private static func runTrackpadCursorMathTests() {
        let fittedW = 390.0
        let fittedH = 243.75
        let diag = DesktopTrackpadCursorMath.step(
            nx: 0.5,
            ny: 0.5,
            dx: 40.0,
            dy: 40.0,
            contentWidth: fittedW,
            contentHeight: fittedH,
            viewportScale: 1.0,
            dt: 1.0 / 60.0
        )
        let screenDx = (diag.nx - 0.5) * fittedW
        let screenDy = (diag.ny - 0.5) * fittedH
        expectTrue(abs(screenDx - screenDy) < 0.001, "portrait fitted dimensions keep horizontal and vertical cursor travel 1:1")
        let slow = DesktopTrackpadCursorMath.step(
            nx: 0.2,
            ny: 0.2,
            dx: 1.0,
            dy: 0.0,
            contentWidth: 400.0,
            contentHeight: 250.0,
            viewportScale: 1.0,
            dt: 1.0 / 60.0
        )
        expectTrue(abs((slow.nx - 0.2) * 400.0 - 1.0) < 0.001, "slow movement tracks finger 1:1 (gain == 1.0)")
        var c120 = (nx: 0.1, ny: 0.1)
        for _ in 0..<2 {
            c120 = DesktopTrackpadCursorMath.step(
                nx: c120.nx,
                ny: c120.ny,
                dx: 2.0,
                dy: 0.0,
                contentWidth: 400.0,
                contentHeight: 250.0,
                viewportScale: 1.0,
                dt: 1.0 / 120.0
            )
        }
        let c60 = DesktopTrackpadCursorMath.step(
            nx: 0.1,
            ny: 0.1,
            dx: 4.0,
            dy: 0.0,
            contentWidth: 400.0,
            contentHeight: 250.0,
            viewportScale: 1.0,
            dt: 1.0 / 60.0
        )
        expectTrue(abs(c120.nx - c60.nx) < 0.0001, "120Hz and 60Hz produce identical cursor travel at the same physical speed")
        let zoomed = DesktopTrackpadCursorMath.step(
            nx: 0.5,
            ny: 0.5,
            dx: 20.0,
            dy: 20.0,
            contentWidth: fittedW,
            contentHeight: fittedH,
            viewportScale: 2.0,
            dt: 1.0 / 60.0
        )
        let unzoomed = DesktopTrackpadCursorMath.step(
            nx: 0.5,
            ny: 0.5,
            dx: 20.0,
            dy: 20.0,
            contentWidth: fittedW,
            contentHeight: fittedH,
            viewportScale: 1.0,
            dt: 1.0 / 60.0
        )
        expectTrue(abs((zoomed.nx - 0.5) * 2.0 - (unzoomed.nx - 0.5)) < 0.0001, "2x zoom halves normalized step to preserve 1:1 screen movement")
    }
    private static func runMacButtonAndMoveCoalescerTests() {
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 0), "left", "button 0 -> left")
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 1), "right", "button 1 -> right")
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 2), "middle", "button 2 -> middle")
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 3), "back", "button 3 -> back (X1)")
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 4), "forward", "button 4 -> forward (X2)")
        expectEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 99), "middle", "unknown button falls back to middle")

        var coalescer = DesktopPointerMoveCoalescer<String>(minInterval: 0.016)
        expectEqual(coalescer.enqueue("m1", now: 1.000), "m1", "first move emits immediately")
        expectEqual(coalescer.enqueue("m2", now: 1.004), nil, "move within 16ms is coalesced")
        expectEqual(coalescer.enqueue("m3", now: 1.008), nil, "latest move replaces pending")
        expectEqual(coalescer.flush(now: 1.010), "m3", "flush before mouseUp emits latest drag coordinate")
        expectEqual(coalescer.flush(now: 1.011), nil, "second flush is empty")
        coalescer.reset()
        expectEqual(coalescer.enqueue("drag1", now: 1.012), "drag1", "reset on mouseDown allows immediate first drag move")
    }
    private static func runAdvancedProtocolTests() {
        let displays = DesktopStageDisplayInfo.parseList(from: [
            ["id": "1", "name": "Main", "width": 2560, "height": 1440, "primary": true],
            ["id": "2", "name": "Side", "width": 1920, "height": 1080, "primary": false]
        ])
        expectEqual(displays.count, 2, "parsed 2 displays")
        expectEqual(displays[0].displayLabel, "Main (2560x1440)", "display label format")
        expectEqual(DesktopStageCursorShape.parse("pointer"), .pointer, "cursor pointer")
        expectEqual(DesktopStageCursorShape.parse("not-allowed"), .notAllowed, "cursor not-allowed")
        expectEqual(DesktopStageCursorShape.parse("none"), .none, "cursor none")

        let pcm = Data([0x01, 0x02, 0x03, 0x04])
        let audioHdr = DesktopV2AudioHeader(ver: 2, codec: 1, channels: 1, reserved: 0, sampleRate: 24_000, ptsUs: 55_000)
        let audioPkt = audioHdr.encode(pcmPayload: pcm)
        expectEqual(audioPkt.count, 20, "audio packet 16B header + 4B PCM")
        do {
            let parsed = try DesktopV2AudioHeader.parse(audioPkt)
            expectEqual(parsed.header, audioHdr, "audio header round-trip")
            expectEqual(parsed.pcmPayload, pcm, "audio PCM payload round-trip")
        } catch {
            failed += 1
            fputs("FAIL [audio header parse] unexpected error: \(error)\n", stderr)
        }

        expectEqual(DesktopSessionTiming.effectiveFirstFrameWatchdogMs(isCellular: false, isRemoteLink: false, tier: .v2HEVC), 3_000, "local HEVC keeps 3s watchdog")
        expectEqual(DesktopSessionTiming.effectiveFirstFrameWatchdogMs(isCellular: false, isRemoteLink: true, tier: .v2H264), 6_000, "remote H264 extends watchdog to 6s")
        expectEqual(DesktopSessionTiming.effectiveFirstFrameWatchdogMs(isCellular: false, isRemoteLink: true, tier: .v2JPEG), 8_000, "remote JPEG extends watchdog to 8s")
        expectEqual(DesktopSessionTiming.effectiveFirstFrameWatchdogMs(isCellular: true, isRemoteLink: false, tier: .v2H264), 8_000, "cellular extends watchdog to 8s")

        let jpegStatus = DesktopSessionTiming.buildConnectStatusText(
            state: .waitingFirstFrame,
            tier: .v2JPEG,
            elapsedSec: 2.8,
            wsOpen: true,
            videoReady: true,
            videoReadyCodec: "jpeg",
            codecConfigReady: false,
            binaryPackets: 0,
            keyFrames: 0,
            formatDescNilDrops: 0,
            layerNilDrops: 0,
            lastServerStage: "",
            lastStageDetail: "",
            lastStageWarning: ""
        )
        expectEqual(jpegStatus.substatus, "Waiting for first JPEG frame…", "v2-jpeg must not claim waiting for codec config")
        expectEqual(jpegStatus.stallHint, "Stream initialized, waiting for first JPEG frame over network.", "v2-jpeg must not claim missing codec configuration")

        let h264NoPkts = DesktopSessionTiming.buildConnectStatusText(
            state: .waitingFirstFrame,
            tier: .v2H264,
            elapsedSec: 2.8,
            wsOpen: true,
            videoReady: true,
            videoReadyCodec: "h264",
            codecConfigReady: false,
            binaryPackets: 0,
            keyFrames: 0,
            formatDescNilDrops: 0,
            layerNilDrops: 0,
            lastServerStage: "",
            lastStageDetail: "",
            lastStageWarning: ""
        )
        expectEqual(h264NoPkts.stallHint, "Stream initialized, but no video packets received yet.", "H264 with 0 packets reports waiting for packets instead of missing codec config")
    }
}

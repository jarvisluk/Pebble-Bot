import Foundation

@main
enum DesktopV2ConformanceTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        expectEqual(condition, true, label, file: file, line: line)
    }

    private static func expectThrows(
        _ expectedError: DesktopV2ParseError? = nil,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line,
        _ block: () throws -> Void
    ) {
        do {
            try block()
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected throw, but succeeded\n", stderr)
        } catch let err as DesktopV2ParseError {
            if let expectedError {
                expectEqual(err, expectedError, label, file: file, line: line)
            } else {
                passed += 1
            }
        } catch {
            if expectedError == nil {
                passed += 1
            } else {
                failed += 1
                fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(String(describing: expectedError))\n  actual:   \(error)\n", stderr)
            }
        }
    }

    private static func hexToData(_ hex: String) -> Data {
        let clean = hex.filter { !$0.isWhitespace }
        precondition(clean.count % 2 == 0, "hex string must have even length")
        var out = Data(capacity: clean.count / 2)
        var idx = clean.startIndex
        while idx < clean.endIndex {
            let next = clean.index(idx, offsetBy: 2)
            let byte = UInt8(clean[idx..<next], radix: 16)!
            out.append(byte)
            idx = next
        }
        return out
    }

    private static func dataToHex(_ data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    private static func locateRepoRoot() -> URL? {
        var dir = URL(fileURLWithPath: FileManager.default.currentDirectoryPath, isDirectory: true)
        for _ in 0..<8 {
            if FileManager.default.fileExists(atPath: dir.appendingPathComponent("go.mod").path) {
                return dir
            }
            let parent = dir.deletingLastPathComponent()
            if parent.path == dir.path { break }
            dir = parent
        }
        return nil
    }

    static func main() {
        runGoldenCodecConfigTests()
        runHeaderAndFramingTests()
        runNegativeRejectionTests()
        runErrorMapperAndTargetResolverTests()
        runStateMachineTests()
        runExternalFixtureTestsIfPresent()

        print("DesktopV2ConformanceTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }

    // MARK: - 1. Golden 86-byte CodecConfig (docs/remote-desktop-v2.md §4.2)

    private static func runGoldenCodecConfigTests() {
        let goldenHex =
            // Header (36 bytes):
            "02010102" +                 // ver=2, msgType=CodecConfig(1), codec=H264(1), flags=ConfigChanged(2)
            "00010000" +                 // streamEpoch=1, reserved=0
            "00000000000f4240" +         // ptsUs=1_000_000
            "00000001" +                 // seq=1
            "00000032" +                 // payloadLen=50
            "07800438" +                 // width=1920, height=1080
            "07800438" +                 // logicalW=1920, logicalH=1080
            "00000000" +                 // logicalX=0, logicalY=0
            // Payload (50 bytes):
            "0b" + "617663312e363430303238" +                             // "avc1.640028" (12B)
            "0014" + "01640028ffe1000567640028ac01000468ce3880" +          // descLen=20 + avcC (22B)
            "02" +                                                        // psCount=2 (1B)
            "07000567640028ac" +                                          // SPS nalType=7 len=5 (8B)
            "08000468ce3880"                                              // PPS nalType=8 len=4 (7B)

        let raw = hexToData(goldenHex)
        expectEqual(raw.count, 86, "golden CodecConfig total length == 86")

        do {
            let pkt = try DesktopV2Packet.parse(raw)
            expectEqual(pkt.header.ver, 0x02, "golden ver")
            expectEqual(pkt.header.msgType, .codecConfig, "golden msgType")
            expectEqual(pkt.header.codec, .h264, "golden codec")
            expectEqual(pkt.header.flags, [.configChanged], "golden flags")
            expectEqual(pkt.header.streamEpoch, 1, "golden streamEpoch")
            expectEqual(pkt.header.reserved, 0, "golden reserved")
            expectEqual(pkt.header.ptsUs, 1_000_000, "golden ptsUs")
            expectEqual(pkt.header.seq, 1, "golden seq")
            expectEqual(pkt.header.payloadLen, 50, "golden payloadLen")
            expectEqual(pkt.header.width, 1920, "golden width")
            expectEqual(pkt.header.height, 1080, "golden height")
            expectEqual(pkt.header.logicalW, 1920, "golden logicalW")
            expectEqual(pkt.header.logicalH, 1080, "golden logicalH")
            expectEqual(pkt.header.logicalX, 0, "golden logicalX")
            expectEqual(pkt.header.logicalY, 0, "golden logicalY")
            expectEqual(pkt.payload.count, 50, "golden payload count")

            let cfg = try DesktopV2CodecConfig.parse(pkt.payload)
            expectEqual(cfg.codecStr, "avc1.640028", "golden codecStr")
            expectEqual(dataToHex(cfg.description), "01640028ffe1000567640028ac01000468ce3880", "golden avcC description")
            expectEqual(cfg.paramSets.count, 2, "golden paramSets count")
            expectEqual(cfg.paramSets[0].nalType, 7, "golden SPS nalType")
            expectEqual(dataToHex(cfg.paramSets[0].data), "67640028ac", "golden SPS bytes")
            expectEqual(cfg.paramSets[1].nalType, 8, "golden PPS nalType")
            expectEqual(dataToHex(cfg.paramSets[1].data), "68ce3880", "golden PPS bytes")

            // Exact byte-for-byte re-encode round-trip.
            let reencodedPayload = cfg.encode()
            expectEqual(reencodedPayload, pkt.payload, "golden CodecConfig payload round-trip")
            let reencodedPacket = DesktopV2Packet(header: pkt.header, payload: reencodedPayload).encode()
            expectEqual(dataToHex(reencodedPacket), goldenHex, "golden 86B packet round-trip")
        } catch {
            failed += 1
            fputs("FAIL [golden CodecConfig parse] unexpected error: \(error)\n", stderr)
        }
    }

    // MARK: - 2. Header Geometry, Signed Coords, Flags, HEVC & StillJPEG

    private static func runHeaderAndFramingTests() {
        // Multi-monitor negative logicalX / logicalY + HEVC VideoFrame + flags + non-zero reserved.
        let avccPayload = hexToData("0000000565888421a0" + "00000003060501")
        expectTrue(DesktopV2CodecConfig.validateAVCCAccessUnit(avccPayload), "valid 2-NALU AVCC payload")

        let hdr = DesktopV2FrameHeader(
            ver: 0x02,
            msgType: .videoFrame,
            codec: .hevc,
            flags: [.key, .discontinuity, .idleHeartbeat],
            streamEpoch: 7,
            reserved: 0,
            ptsUs: 0x0001_0203_0405_0607,
            seq: 42,
            payloadLen: UInt32(avccPayload.count),
            width: 3024,
            height: 1964,
            logicalW: 1512,
            logicalH: 982,
            logicalX: -1920,
            logicalY: -1080
        )
        let encoded = DesktopV2Packet(header: hdr, payload: avccPayload).encode()
        expectEqual(encoded.count, 36 + avccPayload.count, "HEVC packet size")

        do {
            let parsed = try DesktopV2Packet.parse(encoded)
            expectEqual(parsed.header, hdr, "signed negative logicalX/Y and flags round-trip")
            expectEqual(parsed.payload, avccPayload, "HEVC payload preserved")
        } catch {
            failed += 1
            fputs("FAIL [HEVC signed header parse] unexpected error: \(error)\n", stderr)
        }

        // Non-zero reserved bytes are ignored on decode, and encoder always writes 0x0000.
        var reservedNonZero = encoded
        reservedNonZero[6] = 0xAB
        reservedNonZero[7] = 0xCD
        do {
            let parsed = try DesktopV2Packet.parse(reservedNonZero)
            expectEqual(parsed.header.reserved, 0xABCD, "reserved parsed for inspection")
            expectEqual(parsed.encode(), encoded, "encoder normalizes reserved to 0x0000")
        } catch {
            failed += 1
            fputs("FAIL [reserved forward-compat] unexpected error: \(error)\n", stderr)
        }

        // StillJPEG packet (msgType=0x03, codec=0x03, RemoteFallback flag).
        let jpegBytes = hexToData("ffd8ffe000104a464946ffd9")
        let jpegHdr = DesktopV2FrameHeader(
            msgType: .stillJPEG,
            codec: .jpeg,
            flags: [.key, .remoteFallback],
            streamEpoch: 2,
            ptsUs: 2_500_000,
            seq: 9,
            payloadLen: UInt32(jpegBytes.count),
            width: 1280,
            height: 720,
            logicalW: 1280,
            logicalH: 720,
            logicalX: 100,
            logicalY: -50
        )
        let jpegEncoded = DesktopV2Packet(header: jpegHdr, payload: jpegBytes).encode()
        do {
            let parsed = try DesktopV2Packet.parse(jpegEncoded)
            expectEqual(parsed.header.msgType, .stillJPEG, "StillJPEG msgType")
            expectEqual(parsed.header.codec, .jpeg, "StillJPEG codec")
            expectEqual(parsed.header.flags, [.key, .remoteFallback], "StillJPEG flags")
            expectEqual(parsed.header.logicalX, 100, "StillJPEG logicalX")
            expectEqual(parsed.header.logicalY, -50, "StillJPEG logicalY")
            expectEqual(parsed.payload, jpegBytes, "StillJPEG payload")
        } catch {
            failed += 1
            fputs("FAIL [StillJPEG parse] unexpected error: \(error)\n", stderr)
        }

        // Non-zero startIndex Data slice safety.
        let prefixed = Data([0xAA, 0xBB, 0xCC]) + jpegEncoded
        let slice = prefixed.dropFirst(3)
        expectTrue(slice.startIndex == 3, "slice has non-zero startIndex")
        do {
            let parsed = try DesktopV2Packet.parse(slice)
            expectEqual(parsed.header, jpegHdr, "slice parse matches header")
        } catch {
            failed += 1
            fputs("FAIL [slice parse] unexpected error: \(error)\n", stderr)
        }
    }

    // MARK: - 3. Negative / Truncated / Malformed Rejection

    private static func runNegativeRejectionTests() {
        expectThrows(.truncatedHeader(actual: 0), "reject empty packet") {
            _ = try DesktopV2Packet.parse(Data())
        }
        expectThrows(.truncatedHeader(actual: 35), "reject 35-byte truncated header") {
            _ = try DesktopV2Packet.parse(Data(repeating: 0x02, count: 35))
        }

        var badVer = Data(repeating: 0, count: 36)
        badVer[0] = 0x01
        badVer[1] = 0x02
        badVer[2] = 0x01
        expectThrows(.unsupportedVersion(0x01), "reject ver=0x01") {
            _ = try DesktopV2Packet.parse(badVer)
        }

        var badMsgType = Data(repeating: 0, count: 36)
        badMsgType[0] = 0x02
        badMsgType[1] = 0x99
        badMsgType[2] = 0x01
        expectThrows(.unknownMsgType(0x99), "reject unknown msgType") {
            _ = try DesktopV2Packet.parse(badMsgType)
        }

        var badCodec = Data(repeating: 0, count: 36)
        badCodec[0] = 0x02
        badCodec[1] = 0x02
        badCodec[2] = 0x04
        expectThrows(.unknownCodec(0x04), "reject unknown codec") {
            _ = try DesktopV2Packet.parse(badCodec)
        }

        // Codec/msgType mismatch rejections.
        let videoJPEG = hexToData("020203010001000000000000000f424000000001000000050780043807800438000000000000000165")
        expectThrows(.codecMismatch(msgType: .videoFrame, codec: .jpeg), "reject VideoFrame with JPEG codec") {
            _ = try DesktopV2Packet.parse(videoJPEG)
        }
        let stillH264 = hexToData("020301080001000000000000000f42400000000100000004078004380780043800000000ffd8ffd9")
        expectThrows(.codecMismatch(msgType: .stillJPEG, codec: .h264), "reject StillJPEG with H.264 codec") {
            _ = try DesktopV2Packet.parse(stillH264)
        }

        // Zero width/height rejection.
        let zeroDim = hexToData("020201010001000000000000000f424000000001000000050000043807800438000000000000000165")
        expectThrows(.invalidDimensions, "reject zero width dimension") {
            _ = try DesktopV2Packet.parse(zeroDim)
        }

        // Declared payloadLen=10, actual payload=4 (truncated).
        var shortHdr = DesktopV2FrameHeader(
            msgType: .videoFrame,
            codec: .h264,
            flags: [.key],
            streamEpoch: 1,
            ptsUs: 1,
            seq: 1,
            payloadLen: 10,
            width: 1920,
            height: 1080,
            logicalW: 1920,
            logicalH: 1080,
            logicalX: 0,
            logicalY: 0
        ).encode()
        shortHdr.append(Data(repeating: 0x11, count: 4))
        expectThrows(.lengthMismatch(expected: 46, actual: 40), "reject truncated payload") {
            _ = try DesktopV2Packet.parse(shortHdr)
        }

        // Declared payloadLen=2, actual payload=5 (overlong).
        var longHdr = DesktopV2FrameHeader(
            msgType: .videoFrame,
            codec: .h264,
            flags: [.key],
            streamEpoch: 1,
            ptsUs: 1,
            seq: 1,
            payloadLen: 2,
            width: 1920,
            height: 1080,
            logicalW: 1920,
            logicalH: 1080,
            logicalX: 0,
            logicalY: 0
        ).encode()
        longHdr.append(Data(repeating: 0x22, count: 5))
        expectThrows(.lengthMismatch(expected: 38, actual: 41), "reject overlong payload") {
            _ = try DesktopV2Packet.parse(longHdr)
        }

        // Truncated CodecConfig & trailing bytes.
        expectThrows(.truncatedCodecConfig, "reject truncated CodecConfig") {
            _ = try DesktopV2CodecConfig.parse(hexToData("0b617663"))
        }
        let validCfgPayload = DesktopV2CodecConfig(
            codecStr: "avc1.640028",
            description: Data([0x01, 0x02]),
            paramSets: [DesktopV2ParamSet(nalType: 7, data: Data([0x67, 0x64]))]
        ).encode()
        expectThrows(.trailingCodecConfigBytes(remaining: 2), "reject CodecConfig trailing bytes") {
            _ = try DesktopV2CodecConfig.parse(validCfgPayload + Data([0xDE, 0xAD]))
        }

        // Malformed AVCC access units.
        expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(Data()), false, "reject empty AVCC")
        expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(hexToData("00000000")), false, "reject zero-length NALU")
        expectEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(hexToData("00000005aabb")), false, "reject truncated NALU")
    }

    // MARK: - 4. Error Mapper (13 codes) & Canonical Target Resolver

    private static func runErrorMapperAndTargetResolverTests() {
        let expected13: [(String, String)] = [
            ("screen_recording_denied", "deskScreenRecordingDenied"),
            ("accessibility_denied", "deskAccessibilityDenied"),
            ("capture_stalled", "deskCaptureStalled"),
            ("capture_interrupted", "deskCaptureInterrupted"),
            ("stream_timeout", "deskStreamTimeout"),
            ("decoder_failed", "deskDecoderFailed"),
            ("target_offline", "deskTargetOffline"),
            ("input_disabled", "deskInputDisabled"),
            ("input_overloaded", "deskInputOverloaded"),
            ("too_many_viewers", "deskTooManyViewers"),
            ("unsupported_slot", "deskUnsupportedSlot"),
            ("peer_view_disabled", "deskPeerViewDisabled"),
            ("peer_control_disabled", "deskPeerControlDisabled"),
        ]
        expectEqual(DesktopV2ErrorMapper.allErrorCodes.count, 13, "all 13 error codes defined")
        for (code, key) in expected13 {
            expectEqual(DesktopV2ErrorMapper.i18nKey(for: code), key, "error code mapping: \(code)")
        }

        // Canonical local target resolution.
        expectTrue(DesktopTargetResolver.isLocal(target: "", selfHostId: "mac-1"), "empty target is local")
        expectTrue(DesktopTargetResolver.isLocal(target: "local", selfHostId: "mac-1"), "local is local")
        expectTrue(DesktopTargetResolver.isLocal(target: "virtual:1", selfHostId: "mac-1"), "virtual:1 is local")
        expectTrue(DesktopTargetResolver.isLocal(target: "local:virtual:2", selfHostId: "mac-1"), "local:virtual:2 is local")
        expectTrue(DesktopTargetResolver.isLocal(target: "host:mac-1", selfHostId: "mac-1"), "host:<selfHostId> is local")
        expectTrue(DesktopTargetResolver.isLocal(target: "host:mac-1:virtual:1", selfHostId: "mac-1"), "host:<selfHostId>:virtual:1 is local")
        expectEqual(DesktopTargetResolver.isLocal(target: "host:mac-2", selfHostId: "mac-1"), false, "peer host is remote")
        expectEqual(DesktopTargetResolver.isLocal(target: "node:mini", selfHostId: "mac-1"), false, "node target is remote")
        let explicitRemote = [DesktopTargetDescriptor(id: "host:mac-1", canonicalId: "host:mac-1", local: false)]
        expectEqual(
            DesktopTargetResolver.isLocal(target: "host:mac-1", targets: explicitRemote, selfHostId: "mac-1"),
            false,
            "explicit target descriptor local=false takes precedence"
        )
    }

    // MARK: - 5. Unified 9-State FSM Conformance (§6.1)

    private static func runStateMachineTests() {
        // Constants parity check.
        expectEqual(DesktopSessionTiming.wsConnectTimeoutMs, 5_000, "WS_CONNECT_TIMEOUT = 5000ms")
        expectEqual(DesktopSessionTiming.firstFrameWatchdogMs, 4_000, "FIRST_FRAME_WATCHDOG = 4000ms")
        expectEqual(DesktopSessionTiming.pingIntervalMs, 5_000, "PING_INTERVAL = 5000ms")
        expectEqual(DesktopSessionTiming.pongTimeoutMs, 15_000, "PONG_TIMEOUT = 15000ms")
        expectEqual(DesktopSessionTiming.reconnectBackoffMs, [500, 1_000, 2_000, 4_000, 8_000], "RECONNECT_BACKOFF")
        expectEqual(DesktopSessionTiming.streamingResetMs, 10_000, "STREAMING_RESET = 10000ms")
        expectEqual(DesktopSessionTiming.framePollTimeoutMs, 10_000, "FRAME_POLL_TIMEOUT = 10000ms")
        expectEqual(DesktopSessionTiming.framePollErrorThreshold, 2, "FRAME_POLL_ERROR_THRESHOLD = 2")
        expectEqual(DesktopSessionState.allCases.count, 9, "exactly 9 FSM states")

        // Backoff ±20% jitter bounds.
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: 0.0), 500, "backoff[0] center")
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: -1.0), 400, "backoff[0] -20%")
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 0, jitterUnit: 1.0), 600, "backoff[0] +20%")
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 4, jitterUnit: 0.0), 8_000, "backoff[4] center")
        expectEqual(DesktopSessionTiming.backoffDelayMs(attempt: 99, jitterUnit: 0.0), 8_000, "backoff clamps at 8000ms")

        // Full v2 fallback ladder: v2-hevc -> v2-h264 -> v2-jpeg -> degradedPolling -> error (zero infinite spinner).
        let v2LocalCaps = DesktopSessionCapabilities(
            supportsV2: true,
            supportsV2HEVC: true,
            supportsV1H264: true,
            supportsV1HEVC: true,
            isLocalTarget: true,
            clientHWHEVC: true
        )
        expectEqual(
            v2LocalCaps.buildTierLadder(),
            [.v2HEVC, .v2H264, .v2JPEG, .degradedPolling],
            "v2 local HEVC ladder"
        )

        var fsm = DesktopSessionFSM()
        expectEqual(fsm.state, .disconnected, "initial state is disconnected")

        var effects = fsm.handle(.open(capabilities: v2LocalCaps))
        let a1 = fsm.attemptId
        expectEqual(fsm.state, .connecting, "open -> connecting")
        expectEqual(fsm.currentTier, .v2HEVC, "starts on v2-hevc")
        expectTrue(effects.contains(.startVideoWS(attemptId: a1, tier: .v2HEVC, connectTimeoutMs: 5_000)), "starts WS with 5s timeout")

        // Stale attemptId must be ignored.
        let staleEffects = fsm.handle(.wsConnectTimeout(attemptId: a1 - 1))
        expectEqual(staleEffects, [], "stale attemptId ignored")
        expectEqual(fsm.state, .connecting, "state unchanged on stale attemptId")

        // wsOpened -> waitingFirstFrame with 4s watchdog.
        effects = fsm.handle(.wsOpened(attemptId: a1))
        expectEqual(fsm.state, .waitingFirstFrame, "wsOpened -> waitingFirstFrame")
        expectEqual(effects, [.startFirstFrameWatchdog(attemptId: a1, timeoutMs: 4_000)], "4s first-frame watchdog started")

        // 4s first-frame watchdog -> step down to v2-h264.
        _ = fsm.handle(.firstFrameTimeout(attemptId: a1))
        let a2 = fsm.attemptId
        expectEqual(fsm.state, .connecting, "firstFrameTimeout -> connecting next tier")
        expectEqual(fsm.currentTier, .v2H264, "stepped down to v2-h264")
        expectTrue(a2 > a1, "attemptId incremented on tier step-down")

        // Pre-first-frame decode failure -> step down to v2-jpeg.
        _ = fsm.handle(.wsOpened(attemptId: a2))
        _ = fsm.handle(.decoderFailed(attemptId: a2, message: "VT failed"))
        let a3 = fsm.attemptId
        expectEqual(fsm.state, .connecting, "decoderFailed -> connecting next tier")
        expectEqual(fsm.currentTier, .v2JPEG, "stepped down to v2-jpeg")

        // 5s connect timeout on v2-jpeg -> degradedPolling.
        effects = fsm.handle(.wsConnectTimeout(attemptId: a3))
        let a4 = fsm.attemptId
        expectEqual(fsm.state, .degradedPolling, "v2-jpeg timeout -> degradedPolling")
        expectTrue(effects.contains(.startPolling(attemptId: a4)), "starts polling")

        // 2 consecutive HTTP poll errors -> error (never spins forever).
        _ = fsm.handle(.pollError(attemptId: a4, code: "", message: "timeout 1"))
        expectEqual(fsm.state, .degradedPolling, "1 poll error stays polling")
        _ = fsm.handle(.pollError(attemptId: a4, code: "", message: "timeout 2"))
        expectEqual(fsm.state, .error, "2 consecutive poll errors -> error")

        // Error -> switchCompat -> degradedPolling.
        _ = fsm.handle(.switchCompat)
        expectEqual(fsm.state, .degradedPolling, "error switchCompat -> degradedPolling")

        // BlockedPermission from any active state + recovery via permissionGranted.
        _ = fsm.handle(.pollError(attemptId: fsm.attemptId, code: "screen_recording_denied", message: "denied"))
        expectEqual(fsm.state, .blockedPermission, "screen_recording_denied -> blockedPermission")
        expectEqual(fsm.lastErrorCode, "screen_recording_denied", "records screen_recording_denied")
        _ = fsm.handle(.permissionGranted(capabilities: v2LocalCaps))
        expectEqual(fsm.state, .connecting, "permissionGranted -> connecting")

        // Streaming -> Pause -> Resume -> Streaming -> Reconnecting -> Stability reset & 5x error.
        let s1 = fsm.attemptId
        _ = fsm.handle(.wsOpened(attemptId: s1))
        _ = fsm.handle(.firstFrameRendered(attemptId: s1, nowMs: 1_000))
        expectEqual(fsm.state, .streaming, "firstFrameRendered -> streaming")

        _ = fsm.handle(.pause)
        expectEqual(fsm.state, .paused, "pause -> paused")
        _ = fsm.handle(.resume)
        expectEqual(fsm.state, .connecting, "resume -> connecting")
        let s2 = fsm.attemptId
        _ = fsm.handle(.wsOpened(attemptId: s2))
        _ = fsm.handle(.firstFrameRendered(attemptId: s2, nowMs: 2_000))
        expectEqual(fsm.state, .streaming, "resumed -> streaming")

        // 3 consecutive decode failures while streaming -> reconnecting.
        let d1 = fsm.handle(.decoderFailed(attemptId: s2, message: "e1"))
        expectEqual(fsm.state, .streaming, "1st decode failure stays streaming")
        expectEqual(d1, [.requestKeyframe], "1st decode failure requests keyframe")
        _ = fsm.handle(.decoderFailed(attemptId: s2, message: "e2"))
        expectEqual(fsm.state, .streaming, "2nd decode failure stays streaming")
        let d3 = fsm.handle(.decoderFailed(attemptId: s2, message: "e3"), jitterUnit: 0.0)
        expectEqual(fsm.state, .reconnecting, "3rd decode failure -> reconnecting")
        expectTrue(d3.contains(.scheduleReconnect(attemptId: fsm.attemptId, delayMs: 500)), "1st reconnect delay 500ms")

        // Recover to streaming, stream 10s+, verify backoff resets.
        let r1 = fsm.attemptId
        _ = fsm.handle(.reconnectTimerFired(attemptId: r1))
        _ = fsm.handle(.wsOpened(attemptId: r1))
        _ = fsm.handle(.firstFrameRendered(attemptId: r1, nowMs: 5_000))
        expectEqual(fsm.state, .streaming, "reconnected -> streaming")
        _ = fsm.handle(.pongTimeout(attemptId: r1, nowMs: 16_000), jitterUnit: 0.0) // 11s elapsed >= 10s
        expectEqual(fsm.state, .reconnecting, "pongTimeout -> reconnecting")
        expectEqual(fsm.totalReconnectAttempts, 0, "10s streaming reset backoff counter")

        // 3x reconnect fail -> steps down tier; 5x total reconnect fail -> error.
        for _ in 0..<2 {
            let rid = fsm.attemptId
            _ = fsm.handle(.reconnectTimerFired(attemptId: rid))
            _ = fsm.handle(.wsConnectTimeout(attemptId: rid), jitterUnit: 0.0)
            expectEqual(fsm.state, .reconnecting, "stays reconnecting before 3rd fail")
        }
        let r3 = fsm.attemptId
        _ = fsm.handle(.reconnectTimerFired(attemptId: r3))
        _ = fsm.handle(.wsConnectTimeout(attemptId: r3), jitterUnit: 0.0)
        expectEqual(fsm.state, .connecting, "3rd reconnect fail steps down to connecting next tier")
        expectEqual(fsm.currentTier, .v2H264, "stepped down to v2-h264 after 3 reconnect failures")
        expectEqual(fsm.totalReconnectAttempts, 3, "totalReconnectAttempts == 3")

        // v1 compatibility ladder & remote target ladder.
        let v1Caps = DesktopSessionCapabilities(
            supportsV2: false,
            supportsV2HEVC: false,
            supportsV1H264: true,
            supportsV1HEVC: true,
            isLocalTarget: true,
            clientHWHEVC: true
        )
        expectEqual(v1Caps.buildTierLadder(), [.v1HEVC, .v1H264, .degradedPolling], "v1 compatibility ladder")

        let v2RemoteCaps = DesktopSessionCapabilities(
            supportsV2: true,
            supportsV2HEVC: true,
            supportsV1H264: true,
            supportsV1HEVC: true,
            isLocalTarget: false,
            clientHWHEVC: true
        )
        expectEqual(v2RemoteCaps.buildTierLadder(), [.v2JPEG, .degradedPolling], "v2 remote starts directly on v2-jpeg")
    }

    // MARK: - 6. Optional Shared Fixtures (testdata/desktop_v2/*.json)

    private static func runExternalFixtureTestsIfPresent() {
        guard let root = locateRepoRoot() else { return }
        let dir = root.appendingPathComponent("testdata/desktop_v2", isDirectory: true)
        guard FileManager.default.fileExists(atPath: dir.path) else {
            return
        }

        let framingURL = dir.appendingPathComponent("framing_vectors.json")
        if let raw = try? Data(contentsOf: framingURL),
           let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any] {
            let validList = (rootObj["validFrames"] as? [[String: Any]]) ?? (rootObj["valid"] as? [[String: Any]]) ?? []
            for vec in validList {
                let name = (vec["name"] as? String) ?? "fixture"
                guard let hex = vec["hex"] as? String else { continue }
                let bytes = hexToData(hex)
                do {
                    let pkt = try DesktopV2Packet.parse(bytes)
                    if let hdrObj = vec["header"] as? [String: Any] {
                        if let expType = (hdrObj["msgType"] as? NSNumber)?.uint8Value {
                            expectEqual(pkt.header.msgType.rawValue, expType, "fixture[\(name)] msgType")
                        }
                        if let expCodec = (hdrObj["codec"] as? NSNumber)?.uint8Value {
                            expectEqual(pkt.header.codec.rawValue, expCodec, "fixture[\(name)] codec")
                        }
                        if let expX = (hdrObj["logicalX"] as? NSNumber)?.int16Value {
                            expectEqual(pkt.header.logicalX, expX, "fixture[\(name)] logicalX")
                        }
                        if let expY = (hdrObj["logicalY"] as? NSNumber)?.int16Value {
                            expectEqual(pkt.header.logicalY, expY, "fixture[\(name)] logicalY")
                        }
                    }
                    if pkt.header.msgType == .codecConfig {
                        let cfg = try DesktopV2CodecConfig.parse(pkt.payload)
                        if let ccObj = vec["codecConfig"] as? [String: Any],
                           let expStr = ccObj["codecStr"] as? String {
                            expectEqual(cfg.codecStr, expStr, "fixture[\(name)] codecStr")
                        }
                        expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip")
                    } else if pkt.header.msgType == .videoFrame {
                        expectTrue(DesktopV2CodecConfig.validateAVCCAccessUnit(pkt.payload), "fixture[\(name)] AVCC valid")
                        expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip")
                    } else if pkt.header.msgType == .stillJPEG {
                        expectEqual(pkt.encode(), bytes, "fixture[\(name)] round-trip")
                    }
                } catch {
                    failed += 1
                    fputs("FAIL [fixture \(name)] unexpected error: \(error)\n", stderr)
                }
            }

            let fwdList = (rootObj["forwardCompatFrames"] as? [[String: Any]]) ?? []
            for vec in fwdList {
                let name = (vec["name"] as? String) ?? "fwd"
                guard let hex = vec["hex"] as? String else { continue }
                do {
                    let pkt = try DesktopV2Packet.parse(hexToData(hex))
                    if let normHex = vec["normalizedEncodeHex"] as? String {
                        expectEqual(dataToHex(pkt.encode()), normHex.lowercased(), "fixture[\(name)] normalized encode")
                    }
                } catch {
                    failed += 1
                    fputs("FAIL [fixture \(name)] unexpected error: \(error)\n", stderr)
                }
            }

            let invalidList = (rootObj["invalidFrames"] as? [[String: Any]]) ?? (rootObj["invalid"] as? [[String: Any]]) ?? []
            for vec in invalidList {
                let name = (vec["name"] as? String) ?? "invalid"
                guard let hex = vec["hex"] as? String else { continue }
                let bytes = hexToData(hex)
                expectThrows(nil, "fixture[\(name)] rejected") {
                    let pkt = try DesktopV2Packet.parse(bytes)
                    if pkt.header.msgType == .codecConfig {
                        _ = try DesktopV2CodecConfig.parse(pkt.payload)
                    } else if pkt.header.msgType == .videoFrame {
                        if !DesktopV2CodecConfig.validateAVCCAccessUnit(pkt.payload) {
                            throw DesktopV2ParseError.invalidAccessUnit
                        }
                    }
                }
            }
        }

        let controlURL = dir.appendingPathComponent("control_vectors.json")
        if let raw = try? Data(contentsOf: controlURL),
           let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any],
           let errList = rootObj["errorCodes"] as? [[String: Any]] {
            for item in errList {
                guard let code = item["code"] as? String,
                      let key = item["i18nKey"] as? String else { continue }
                expectEqual(DesktopV2ErrorMapper.i18nKey(for: code), key, "control fixture error code \(code)")
            }
        }

        let fsmURL = dir.appendingPathComponent("state_machine_vectors.json")
        if let raw = try? Data(contentsOf: fsmURL),
           let rootObj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any] {
            if let consts = rootObj["constants"] as? [String: Any] {
                if let v = (consts["wsConnectTimeoutMs"] as? NSNumber)?.intValue {
                    expectEqual(DesktopSessionTiming.wsConnectTimeoutMs, v, "fsm fixture wsConnectTimeoutMs")
                }
                if let v = (consts["firstFrameWatchdogMs"] as? NSNumber)?.intValue {
                    expectEqual(DesktopSessionTiming.firstFrameWatchdogMs, v, "fsm fixture firstFrameWatchdogMs")
                }
                if let v = (consts["pingIntervalMs"] as? NSNumber)?.intValue {
                    expectEqual(DesktopSessionTiming.pingIntervalMs, v, "fsm fixture pingIntervalMs")
                }
                if let v = (consts["pongTimeoutMs"] as? NSNumber)?.intValue {
                    expectEqual(DesktopSessionTiming.pongTimeoutMs, v, "fsm fixture pongTimeoutMs")
                }
                if let v = (consts["framePollTimeoutMs"] as? NSNumber)?.intValue {
                    expectEqual(DesktopSessionTiming.framePollTimeoutMs, v, "fsm fixture framePollTimeoutMs")
                }
            }
            if let cases = rootObj["localTargetCases"] as? [[String: Any]] {
                for c in cases {
                    let name = (c["name"] as? String) ?? "local_case"
                    let target = (c["target"] as? String) ?? ""
                    let selfHostId = (c["selfHostId"] as? String) ?? ""
                    let targetLocalFlag = (c["targetLocalFlag"] as? Bool) ?? false
                    let expectedLocal = (c["expectedLocal"] as? Bool) ?? false
                    let descriptors = targetLocalFlag
                        ? [DesktopTargetDescriptor(id: target, canonicalId: target, local: true)]
                        : []
                    expectEqual(
                        DesktopTargetResolver.isLocal(target: target, targets: descriptors, selfHostId: selfHostId),
                        expectedLocal,
                        "fsm fixture localTargetCase[\(name)]"
                    )
                }
            }
        }
    }
}

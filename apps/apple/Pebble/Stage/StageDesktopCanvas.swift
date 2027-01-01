import Observation; import SwiftUI; import UniformTypeIdentifiers; @MainActor @Observable
final class DesktopStageCoordinator {
    var fsm = DesktopSessionFSM()
    var fallbackImage: PlatformImage?; var fallbackMeta: H264StreamMeta?
    var frameFps: Int = 0; var frameBitrateKbps: Int = 0; var lastTargetState: String = ""; var wakingTarget: Bool = false
    var connectDiagnostics: PebbleConnectDiagnostics? = nil
    @ObservationIgnored private var connectTimerTask: Task<Void, Never>?
    @ObservationIgnored private var firstFrameWatchdogTask: Task<Void, Never>?
    @ObservationIgnored private var reconnectTimerTask: Task<Void, Never>?
    @ObservationIgnored private var stabilityTimerTask: Task<Void, Never>?
    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var diagTickerTask: Task<Void, Never>?
    @ObservationIgnored private var epochWatchdogResetCount: Int = 0
    @ObservationIgnored private var epochWatchdogResetAttemptId: Int = 0
    @ObservationIgnored private var activeTraceId: String = ""
    @ObservationIgnored private var attemptStartedAt: CFAbsoluteTime = 0
    @ObservationIgnored private var connectSteps: [PebbleConnectStep] = []
    @ObservationIgnored private var lastConnectStageEvent: DesktopConnectStageEvent? = nil
    @ObservationIgnored private weak var hub: HubStore?
    @ObservationIgnored private var activeTarget: String = "local"; @ObservationIgnored private var activeViewOnly: Bool = false; @ObservationIgnored private var activePreset: String = "auto"; @ObservationIgnored private var activeTargetFPS: Int = 0; @ObservationIgnored private var wsReconnectSeq: Int = 0; func bind(hub: HubStore, target: String, viewOnly: Bool = false, preset: String = "auto", fps: Int = 0) { self.hub = hub; self.activeTarget = target.isEmpty ? "local" : target; self.activeViewOnly = viewOnly; let cleanPreset = preset.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); self.activePreset = cleanPreset.isEmpty ? "auto" : cleanPreset; self.activeTargetFPS = (fps == 15 || fps == 30 || fps == 60 || fps == 120) ? fps : 0 }; func capabilities(for hub: HubStore, target: String) -> DesktopSessionCapabilities { DesktopSessionCapabilities(supportsV2: hub.supports("desktop.v2"), supportsV2HEVC: hub.supports("desktop.v2_hevc"), supportsV1H264: hub.supports("desktop.ws_h264"), supportsV1HEVC: hub.supports("desktop.ws_hevc"), isLocalTarget: hub.isLocalDesktopTarget(target), clientHWHEVC: platformSupportsHardwareHEVC(), supportsV2RemoteVideo: hub.supports("desktop.v2_remote_video")) }
    func open(hub: HubStore, target: String, viewOnly: Bool = false, preset: String = "auto", fps: Int = 0) { bind(hub: hub, target: target, viewOnly: viewOnly, preset: preset, fps: fps); lastTargetState = ""; if let cached = hub.desktopStream.cachedFallback(for: activeTarget) { fallbackImage = cached.image; fallbackMeta = cached.meta } else { fallbackImage = nil; fallbackMeta = nil }; frameFps = 0; frameBitrateKbps = 0; let caps = capabilities(for: hub, target: activeTarget); dispatch(.open(capabilities: caps)) }
    func setQualityPreset(_ preset: String) {
        let clean = preset.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let next = clean.isEmpty ? "auto" : clean
        guard activePreset != next else { return }
        activePreset = next
        guard let hub else { return }
        if fsm.state == .streaming && hub.desktopStream.controller.isAlive {
            hub.desktopStream.controller.setPreset(next, fps: activeTargetFPS)
            return
        }
        wsReconnectSeq += 1
        if fsm.state == .waitingFirstFrame || fsm.state == .connecting || fsm.state == .reconnecting {
            manualRetry()
        }
    }
    func setTargetFPS(_ fps: Int) {
        let next = (fps == 15 || fps == 30 || fps == 60 || fps == 120) ? fps : 0
        guard activeTargetFPS != next else { return }
        activeTargetFPS = next
        guard let hub else { return }
        if fsm.state == .streaming && hub.desktopStream.controller.isAlive {
            hub.desktopStream.controller.setTargetFPS(next)
            return
        }
        wsReconnectSeq += 1
        if fsm.state == .waitingFirstFrame || fsm.state == .connecting || fsm.state == .reconnecting {
            manualRetry()
        }
    }
    func manualRetry() { guard let hub else { return }; hub.desktopStream.cancelPrewarm(); lastTargetState = ""; fallbackImage = nil; fallbackMeta = nil; frameFps = 0; frameBitrateKbps = 0; let caps = capabilities(for: hub, target: activeTarget); dispatch(.manualRetry(capabilities: caps)) }; func switchCompat() { dispatch(.switchCompat) }; func pause() { hub?.desktopStream.controller.sendPause(); dispatch(.pause) }; func resume() { dispatch(.resume) }; func setBackgroundPaused(_ paused: Bool) { guard fsm.state == .streaming || fsm.state == .waitingFirstFrame || fsm.state == .connecting else { return }; hub?.desktopStream.controller.setSoftPaused(paused) }; func disconnect(clearImage: Bool = false, deferred: Bool = false) { cancelAllTasks(); let effects = fsm.handle(.disconnect); apply(effects: effects, clearImageOnStop: clearImage, deferStopTransport: deferred) }
    func notifyPermissionDenied(message: String) { let aid = fsm.attemptId; dispatch(.serverError(attemptId: aid, code: "screen_recording_denied", message: message, retryable: false)) }; func notifyControlTargetState(state: String, code: String, error: String) { let clean = state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if !clean.isEmpty { lastTargetState = clean }; ClientDiagnosticsLogger.shared.log(clean == "live" ? "info" : "warn", category: "desktop", "control target_state", fields: ["target": activeTarget, "state": clean, "code": code, "fsmState": fsm.state.rawValue, "error": error]); if clean == "offline" && fsm.state == .streaming { return }; if clean == "live" && fsm.state == .error && fsm.lastErrorCode == "target_offline" { manualRetry(); return }; let aid = fsm.attemptId; dispatch(.targetStateChanged(attemptId: aid, state: clean, code: code, message: error)) }; func wakeAndRetry() async { guard let hub, !wakingTarget else { return }; wakingTarget = true; defer { wakingTarget = false }; try? await hub.wakeDesktopTarget(activeTarget); manualRetry() }
    func dispatch(_ event: DesktopSessionEvent) { let prevState = fsm.state; let prevTier = fsm.currentTier; let effects = fsm.handle(event); if fsm.state != prevState || fsm.currentTier != prevTier || fsm.state == .error { let lvl = (fsm.state == .error || fsm.state == .blockedPermission) ? "error" : (fsm.state == .reconnecting ? "warn" : "info"); ClientDiagnosticsLogger.shared.log(lvl, category: "desktop", "fsm transition \(prevState.rawValue) -> \(fsm.state.rawValue)", fields: ["target": activeTarget, "tier": fsm.currentTier.rawValue, "attemptId": "\(fsm.attemptId)", "traceId": activeTraceId, "errorCode": fsm.lastErrorCode, "error": fsm.lastErrorMessage]) }; if fsm.state == .streaming || fsm.state == .disconnected || fsm.state == .paused || fsm.state == .blockedPermission || fsm.state == .error { diagTickerTask?.cancel(); diagTickerTask = nil; connectDiagnostics = nil }; let shouldClearImage = (fsm.state == .blockedPermission || fsm.state == .disconnected); apply(effects: effects, clearImageOnStop: shouldClearImage) }; private func nowMs() -> Int64 { Int64(Date().timeIntervalSince1970 * 1000) }; private func cancelAllTasks() { connectTimerTask?.cancel(); connectTimerTask = nil; firstFrameWatchdogTask?.cancel(); firstFrameWatchdogTask = nil; reconnectTimerTask?.cancel(); reconnectTimerTask = nil; stabilityTimerTask?.cancel(); stabilityTimerTask = nil; pollTask?.cancel(); pollTask = nil; diagTickerTask?.cancel(); diagTickerTask = nil }
    private func apply(effects: [DesktopSessionEffect], clearImageOnStop: Bool, deferStopTransport: Bool = false) {
        let adoptingPrewarm: Bool = {
            guard let hub else { return false }
            for effect in effects {
                if case .startVideoWS(_, let tier, _) = effect {
                    return hub.desktopStream.canAdoptPrewarm(hub: hub, target: activeTarget, codec: tier.codecQuery, isV2: tier.isV2, viewOnly: activeViewOnly)
                }
            }
            return false
        }()
        for effect in effects { switch effect { case .cancelTimers: connectTimerTask?.cancel(); connectTimerTask = nil; firstFrameWatchdogTask?.cancel(); firstFrameWatchdogTask = nil; reconnectTimerTask?.cancel(); reconnectTimerTask = nil; case .stopTransport: pollTask?.cancel(); pollTask = nil; stabilityTimerTask?.cancel(); stabilityTimerTask = nil; if adoptingPrewarm { break }; if deferStopTransport { let expectedAttemptId = fsm.attemptId; let targetHub = hub; Task { @MainActor [weak self] in await Task.yield(); guard let self, self.fsm.attemptId == expectedAttemptId, self.fsm.state == .disconnected else { return }; targetHub?.desktopStream.release(owner: .stage, hub: targetHub, immediate: true, clearImage: clearImageOnStop) } } else { hub?.desktopStream.release(owner: .stage, hub: hub, immediate: true, clearImage: clearImageOnStop) }; case .requestKeyframe: hub?.desktopStream.controller.requestKeyframe(reason: "fsm_effect"); case .startVideoWS(let attemptId, let tier, let connectTimeoutMs): startVideoWS(attemptId: attemptId, tier: tier, connectTimeoutMs: connectTimeoutMs); case .startFirstFrameWatchdog(let attemptId, let timeoutMs): startFirstFrameWatchdog(attemptId: attemptId, timeoutMs: timeoutMs); case .startPolling(let attemptId): startPolling(attemptId: attemptId); case .scheduleReconnect(let attemptId, let delayMs): scheduleReconnect(attemptId: attemptId, delayMs: delayMs) } }
    }
    private func appendConnectStep(_ label: String, detail: String = "", isWarning: Bool = false) {
        let elapsed = attemptStartedAt > 0 ? max(0, Int((CFAbsoluteTimeGetCurrent() - attemptStartedAt) * 1000)) : 0
        connectSteps.append(PebbleConnectStep(elapsedMs: elapsed, label: label, detail: detail, isWarning: isWarning))
        if connectSteps.count > 20 { connectSteps.removeFirst(connectSteps.count - 20) }
    }
    private func handleEpochChanged(attemptId: Int, epoch: UInt16) {
        guard fsm.attemptId == attemptId, fsm.state == .waitingFirstFrame || fsm.state == .connecting || fsm.state == .reconnecting else { return }
        if epochWatchdogResetAttemptId != attemptId {
            epochWatchdogResetAttemptId = attemptId
            epochWatchdogResetCount = 0
        }
        if epochWatchdogResetCount < DesktopSessionTiming.maxEpochWatchdogResets {
            epochWatchdogResetCount += 1
            appendConnectStep("Epoch \(epoch)", detail: "reset \(epochWatchdogResetCount)/\(DesktopSessionTiming.maxEpochWatchdogResets)")
            startFirstFrameWatchdog(attemptId: attemptId, timeoutMs: DesktopSessionTiming.firstFrameWatchdogMs)
        } else {
            appendConnectStep("Epoch \(epoch)", detail: "watchdog cap reached", isWarning: true)
            ClientDiagnosticsLogger.shared.log("warn", category: "connect", "epoch_watchdog_cap_reached", fields: ["traceId": activeTraceId, "attemptId": "\(attemptId)", "target": activeTarget, "epoch": "\(epoch)", "resets": "\(epochWatchdogResetCount)"])
        }
        refreshConnectDiagnostics()
    }
    static func resolveInferredRoute(
        serverRoute: String,
        isCellular: Bool,
        isTailcat: Bool,
        isTailscale: Bool,
        isRemoteTunnel: Bool,
        isSameHostLocalTarget: Bool
    ) -> String {
        let clean = serverRoute.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if clean == "relay" {
            return "relay"
        }
        let isLocalOrLAN = clean.isEmpty || clean == "local" || clean == "lan" || clean == "lan-direct"
        if isCellular {
            if isLocalOrLAN || clean == "ws" || clean == "wan-direct" || clean == "wan" {
                return "cellular"
            }
            return clean
        }
        if isTailcat {
            return isLocalOrLAN ? "tailcat" : clean
        }
        if isTailscale {
            return isLocalOrLAN ? "tailscale" : clean
        }
        if isRemoteTunnel {
            if clean.isEmpty || clean == "local" {
                return "ws"
            }
            return clean
        }
        if !clean.isEmpty {
            return clean
        }
        return isSameHostLocalTarget ? "local" : "ws"
    }
    private func isRemoteConnectionLink() -> Bool {
        guard let hub else { return false }
        if !hub.isLocalDesktopTarget(activeTarget) { return true }
        if hub.isTailcat || hub.isTailscale || (hub.managedMode && hub.managedIsRemote) {
            return true
        }
        if let server = hub.activeServer {
            let rawAddr = hub.usingStandby ? (server.standbyAddress ?? server.address) : server.address
            let norm = normalizeAddress(rawAddr)
            if norm.isMesh || norm.isTailcat || norm.isTailscale {
                return true
            }
        }
        return false
    }
    private func refreshConnectDiagnostics() {
        let state = fsm.state
        guard state == .connecting || state == .waitingFirstFrame || (state == .degradedPolling && fallbackImage == nil) else {
            if connectDiagnostics != nil { connectDiagnostics = nil }
            return
        }
        let snap = hub?.desktopStream.controller.connectTelemetrySnapshot()
        let elapsedSec = attemptStartedAt > 0 ? max(0, CFAbsoluteTimeGetCurrent() - attemptStartedAt) : Double(snap?.elapsedMs ?? 0) / 1000.0
        let rawServerRoute: String
        if let r = snap?.route, !r.isEmpty {
            rawServerRoute = r
        } else if let evRoute = lastConnectStageEvent?.route, !evRoute.isEmpty {
            rawServerRoute = evRoute
        } else {
            rawServerRoute = ""
        }
        let isRemoteTunnel: Bool = {
            guard let hub else { return false }
            if hub.isTailcat || hub.isTailscale || (hub.managedMode && hub.managedIsRemote) {
                return true
            }
            if let server = hub.activeServer {
                let rawAddr = hub.usingStandby ? (server.standbyAddress ?? server.address) : server.address
                let norm = normalizeAddress(rawAddr)
                if norm.isMesh || norm.isTailcat || norm.isTailscale {
                    return true
                }
            }
            return false
        }()
        let isSameHostLocalTarget: Bool = {
            guard let hub, hub.isLocalDesktopTarget(activeTarget), !isRemoteTunnel else { return false }
            if let sameHost = hub.effectiveClientSameHost {
                return sameHost
            }
            return hub.managedMode ? !hub.managedIsRemote : DesktopTargetResolver.isLoopbackURL(hub.baseURL)
        }()
        let inferredRoute = Self.resolveInferredRoute(
            serverRoute: rawServerRoute,
            isCellular: hub?.isCellularNetwork ?? false,
            isTailcat: hub?.isTailcat ?? false,
            isTailscale: hub?.isTailscale ?? false,
            isRemoteTunnel: isRemoteTunnel,
            isSameHostLocalTarget: isSameHostLocalTarget
        )
        let wsOpen = snap?.wsOpen ?? (state == .waitingFirstFrame)
        let videoReady = snap?.videoReady ?? false
        let videoReadyCodec = snap?.videoReadyCodec ?? ""
        let codecConfigReady = snap?.codecConfigReady ?? false
        let binaryPackets = snap?.binaryPackets ?? 0
        let keyFrames = snap?.keyFrames ?? 0
        let droppedNonKey = snap?.droppedNonKey ?? 0
        let formatDescNilDrops = snap?.formatDescNilDrops ?? 0
        let layerNilDrops = snap?.layerNilDrops ?? 0
        let keyframeRequestsSent = snap?.keyframeRequestsSent ?? 0
        let lastServerStage = snap?.lastServerStage ?? lastConnectStageEvent?.stage ?? ""
        let statusText = DesktopSessionTiming.buildConnectStatusText(
            state: state,
            tier: fsm.currentTier,
            elapsedSec: elapsedSec,
            wsOpen: wsOpen,
            videoReady: videoReady,
            videoReadyCodec: videoReadyCodec,
            codecConfigReady: codecConfigReady,
            binaryPackets: binaryPackets,
            keyFrames: keyFrames,
            formatDescNilDrops: formatDescNilDrops,
            layerNilDrops: layerNilDrops,
            lastServerStage: lastServerStage,
            lastStageDetail: lastConnectStageEvent?.detail ?? "",
            lastStageWarning: lastConnectStageEvent?.warning ?? ""
        )
        let substatus = statusText.substatus
        let stallHint = statusText.stallHint
        connectDiagnostics = PebbleConnectDiagnostics(
            traceId: snap?.traceId.isEmpty == false ? (snap?.traceId ?? activeTraceId) : activeTraceId,
            target: activeTarget,
            route: inferredRoute,
            tier: fsm.currentTier.rawValue,
            substatus: substatus,
            elapsedSec: elapsedSec,
            wsOpen: wsOpen,
            videoReady: videoReady,
            codecConfigReady: codecConfigReady,
            binaryPackets: binaryPackets,
            keyFrames: keyFrames,
            droppedNonKey: droppedNonKey,
            formatDescNilDrops: formatDescNilDrops,
            layerNilDrops: layerNilDrops,
            keyframeRequestsSent: keyframeRequestsSent,
            lastServerStage: lastServerStage,
            stallHint: stallHint,
            steps: connectSteps
        )
    }
    private func startDiagTicker(attemptId: Int) {
        diagTickerTask?.cancel()
        refreshConnectDiagnostics()
        diagTickerTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 250_000_000)
                guard let self, !Task.isCancelled, self.fsm.attemptId == attemptId else { break }
                let st = self.fsm.state
                if st != .connecting && st != .waitingFirstFrame && !(st == .degradedPolling && self.fallbackImage == nil) {
                    break
                }
                self.refreshConnectDiagnostics()
            }
        }
    }
    private func startVideoWS(attemptId: Int, tier: DesktopTransportTier, connectTimeoutMs: Int) {
        guard let hub else { return }; pollTask?.cancel(); pollTask = nil; wsReconnectSeq += 1; epochWatchdogResetCount = 0; epochWatchdogResetAttemptId = attemptId; lastConnectStageEvent = nil; connectSteps = []; activeTraceId = DesktopSessionTiming.makeTraceId(); attemptStartedAt = CFAbsoluteTimeGetCurrent(); appendConnectStep("Opening stream", detail: tier.rawValue); let preserveLast = (fsm.state == .reconnecting || fsm.hasRenderedFrameInSession); let effectiveConnectTimeoutMs = hub.isCellularNetwork ? max(connectTimeoutMs, DesktopSessionTiming.wsConnectTimeoutCellularMs) : connectTimeoutMs; connectTimerTask?.cancel(); connectTimerTask = Task { [weak self] in try? await Task.sleep(nanoseconds: UInt64(effectiveConnectTimeoutMs) * 1_000_000); guard let self, !Task.isCancelled else { return }; self.appendConnectStep("WS connect timeout", isWarning: true); self.dispatch(.wsConnectTimeout(attemptId: attemptId)) }
        let callbacks = DesktopStreamCallbacks(
            onWSOpened: { [weak self] aid in
                guard let self else { return }
                self.connectTimerTask?.cancel(); self.connectTimerTask = nil
                self.appendConnectStep("WebSocket open")
                self.dispatch(.wsOpened(attemptId: aid))
                self.refreshConnectDiagnostics()
            },
            onFirstFrame: { [weak self] aid in
                guard let self else { return }
                self.dispatch(.firstFrameRendered(attemptId: aid, nowMs: self.nowMs()))
                self.scheduleStreamingStabilityReset(attemptId: aid)
            },
            onDecodeFailure: { [weak self] aid, detail in
                guard let self else { return }
                self.appendConnectStep("Decode failure", detail: detail, isWarning: true)
                self.refreshConnectDiagnostics()
                self.dispatch(.decoderFailed(attemptId: aid, message: detail))
            },
            onServerError: { [weak self] aid, code, msg, retryable in
                guard let self else { return }
                self.appendConnectStep("Server error", detail: code.isEmpty ? msg : code, isWarning: true)
                self.dispatch(.serverError(attemptId: aid, code: code, message: msg, retryable: retryable))
            },
            onTargetState: { [weak self] aid, state, code, msg in
                guard let self else { return }
                let clean = state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if !clean.isEmpty { self.lastTargetState = clean }
                if clean == "offline" && self.fsm.state == .streaming { return }
                self.dispatch(.targetStateChanged(attemptId: aid, state: clean, code: code, message: msg))
            },
            onStreamDropped: { [weak self] aid, code, msg in
                guard let self else { return }
                self.appendConnectStep("Stream dropped", detail: code.isEmpty ? msg : code, isWarning: true)
                self.dispatch(.streamDropped(attemptId: aid, code: code, message: msg, nowMs: self.nowMs()))
            },
            onPongTimeout: { [weak self] aid in
                guard let self else { return }
                self.dispatch(.pongTimeout(attemptId: aid, nowMs: self.nowMs()))
            },
            onProbeFailed: { [weak self] aid in
                guard let self else { return }
                self.dispatch(.probeFailed(attemptId: aid, nowMs: self.nowMs()))
            },
            onEpochChanged: { [weak self] aid, epoch in
                self?.handleEpochChanged(attemptId: aid, epoch: epoch)
            },
            onConnectStage: { [weak self] aid, ev in
                guard let self, self.fsm.attemptId == aid else { return }
                self.lastConnectStageEvent = ev
                let label = ev.stage.isEmpty ? "Server stage" : ev.stage
                let detail = !ev.warning.isEmpty ? ev.warning : ev.detail
                self.appendConnectStep(label, detail: detail, isWarning: !ev.warning.isEmpty || !ev.errorCode.isEmpty)
                self.refreshConnectDiagnostics()
            },
            onVideoReady: { [weak self] aid, codec, backend, _ in
                guard let self, self.fsm.attemptId == aid else { return }
                let detail = [codec, backend].filter { !$0.isEmpty }.joined(separator: " · ")
                self.appendConnectStep("Stream ready", detail: detail)
                self.refreshConnectDiagnostics()
            },
            onCodecConfig: { [weak self] aid, codec, w, h in
                guard let self, self.fsm.attemptId == aid else { return }
                let dims = (w > 0 && h > 0) ? "\(w)x\(h)" : ""
                self.appendConnectStep("Codec config", detail: [codec, dims].filter { !$0.isEmpty }.joined(separator: " "))
                self.refreshConnectDiagnostics()
            },
            onFirstKeyframe: { [weak self] aid, byteLen in
                guard let self, self.fsm.attemptId == aid else { return }
                self.appendConnectStep("First keyframe", detail: "\(byteLen) B")
                self.refreshConnectDiagnostics()
            }
        )
        if let adopted = hub.desktopStream.acquire(owner: .stage, hub: hub, target: activeTarget, codec: tier.codecQuery, preset: activePreset, fps: activeTargetFPS, isV2: tier.isV2, viewOnly: activeViewOnly, trackFPS: true, reconnectGen: wsReconnectSeq, attemptId: attemptId, preserveDisplayedFrame: preserveLast, traceId: activeTraceId, tier: tier.rawValue, callbacks: callbacks) {
            if !adopted.traceId.isEmpty { activeTraceId = adopted.traceId }
            if adopted.startedAt > 0 { attemptStartedAt = adopted.startedAt }
        }
        startDiagTicker(attemptId: attemptId)
    }
    private func startFirstFrameWatchdog(attemptId: Int, timeoutMs: Int) { firstFrameWatchdogTask?.cancel(); let effectiveTimeoutMs = DesktopSessionTiming.effectiveFirstFrameWatchdogMs(baseTimeoutMs: timeoutMs, isCellular: hub?.isCellularNetwork ?? false, isRemoteLink: isRemoteConnectionLink(), tier: fsm.currentTier); firstFrameWatchdogTask = Task { [weak self] in try? await Task.sleep(nanoseconds: UInt64(effectiveTimeoutMs) * 1_000_000); guard let self, !Task.isCancelled else { return }; self.hub?.desktopStream.controller.logFirstFrameTimeout(attemptId: attemptId); self.appendConnectStep("First frame timeout", isWarning: true); self.dispatch(.firstFrameTimeout(attemptId: attemptId)) } }; private func scheduleStreamingStabilityReset(attemptId: Int) { stabilityTimerTask?.cancel(); let delayNs = UInt64(DesktopSessionTiming.streamingResetMs) * 1_000_000; stabilityTimerTask = Task { [weak self] in try? await Task.sleep(nanoseconds: delayNs); guard let self, !Task.isCancelled else { return }; self.dispatch(.streamingHeartbeat(attemptId: attemptId, nowMs: self.nowMs())) } }; private func scheduleReconnect(attemptId: Int, delayMs: Int) { reconnectTimerTask?.cancel(); reconnectTimerTask = Task { [weak self] in try? await Task.sleep(nanoseconds: UInt64(delayMs) * 1_000_000); guard let self, !Task.isCancelled else { return }; self.dispatch(.reconnectTimerFired(attemptId: attemptId)) } }
    private func startPolling(attemptId: Int) { guard let hub else { return }; pollTask?.cancel(); if fallbackImage == nil, let cached = hub.desktopStream.cachedFallback(for: activeTarget) { fallbackImage = cached.image; fallbackMeta = cached.meta }; if fallbackImage == nil { activeTraceId = DesktopSessionTiming.makeTraceId(); attemptStartedAt = CFAbsoluteTimeGetCurrent(); lastConnectStageEvent = nil; connectSteps = []; appendConnectStep("Compat polling"); startDiagTicker(attemptId: attemptId) }; let target = activeTarget; pollTask = Task { [weak self] in await self?.runPollLoop(hub: hub, target: target, attemptId: attemptId) } }
    private func runPollLoop(hub: HubStore, target: String, attemptId: Int) async {
        var windowFrames = 0; var windowBytes = 0; var fpsWindowStart = Date()
        while !Task.isCancelled && fsm.attemptId == attemptId && fsm.state == .degradedPolling {
            let t0 = Date(); var sleepNs: UInt64 = 350_000_000
            do {
                let fr = try await hub.fetchDesktopFrame(target, viewOnly: activeViewOnly); guard !Task.isCancelled, fsm.attemptId == attemptId, fsm.state == .degradedPolling else { break }; let decodedPair: (PlatformImage, Int)? = await Task.detached(priority: .userInitiated) { guard !fr.jpegBase64.isEmpty, let data = Data(base64Encoded: fr.jpegBase64), let img = decodePlatformImageSync(from: data) else { return nil }; return (img, data.count) }.value; guard !Task.isCancelled, fsm.attemptId == attemptId, fsm.state == .degradedPolling else { break }
                if let (img, byteCount) = decodedPair { let iw = (fr.imageWidth ?? 0) > 0 ? fr.imageWidth! : Double(img.size.width); let ih = (fr.imageHeight ?? 0) > 0 ? fr.imageHeight! : Double(img.size.height); let nextMeta = H264StreamMeta(imageWidth: iw, imageHeight: ih, logicalX: fr.logicalX ?? 0, logicalY: fr.logicalY ?? 0, logicalWidth: (fr.logicalWidth ?? 0) > 0 ? fr.logicalWidth! : 1440, logicalHeight: (fr.logicalHeight ?? 0) > 0 ? fr.logicalHeight! : 900, fps: max(1, frameFps), codec: "jpeg", preset: "frame", bitrateKbps: frameBitrateKbps); fallbackMeta = nextMeta; fallbackImage = img; hub.desktopStream.cacheFallbackFrame(target: target, image: img, meta: nextMeta); windowFrames += 1; windowBytes += byteCount; let elapsedWindow = Date().timeIntervalSince(fpsWindowStart); if elapsedWindow >= 1.0 { frameFps = max(1, Int((Double(windowFrames) / elapsedWindow).rounded())); frameBitrateKbps = Int(((Double(windowBytes) * 8.0) / (elapsedWindow * 1000.0)).rounded()); windowFrames = 0; windowBytes = 0; fpsWindowStart = Date() }; dispatch(.pollFrameRendered(attemptId: attemptId)) }; let elapsedNs = UInt64(max(0, Date().timeIntervalSince(t0)) * 1_000_000_000); sleepNs = elapsedNs >= 230_000_000 ? 120_000_000 : (350_000_000 - elapsedNs)
            } catch { if Task.isCancelled { break }; let code = (error as? HubError)?.code ?? ""; let msg = errText(error, hub.t("connFailed")); dispatch(.pollError(attemptId: attemptId, code: code, message: msg)); if fsm.state != .degradedPolling { break }; sleepNs = 1_200_000_000 }
            try? await Task.sleep(nanoseconds: sleepNs)
        }
    }
}
struct StageDesktopCanvas: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.hubCompact) private var compact; @Environment(\.palette) private var p; @Environment(\.scenePhase) private var scenePhase; @Environment(\.accessibilityReduceMotion) private var reduceMotion; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubDesktopKeepalive) private var desktopKeepalive; @Environment(\.hubDesktopBackgroundPaused) private var desktopBackgroundPaused; var isActive: Bool
    var resolvedBotId: String?
    var inWideStage: Bool; @Binding var captureShortcuts: Bool; var isSelfControl: Bool = false; var otherTargets: [DesktopTarget] = []; var onSelectTarget: ((String) -> Void)? = nil; @Binding var target: String; @Binding var streaming: Bool; @Binding var showText: Bool; @Binding var draft: String; @Binding var pointerMode: DesktopPointerMode; @Binding var streamMode: StreamMode; @Binding var sessionState: DesktopSessionState
    @Binding var fallbackImage: PlatformImage?
    @Binding var frameFps: Int; @Binding var error: String; var streamCtrl: H264StreamController; @Binding var draftFocused: Bool; var fullscreenMode: DesktopFullscreenMode = .none; var fullscreenSafeInsets: EdgeInsets = EdgeInsets(); var onTogglePageFullscreen: (() -> Void)? = nil; var onToggleDisplayFullscreen: (() -> Void)? = nil; var standalone: Bool = false; var allTargets: [DesktopTarget] = []; var onOpenAllScreens: (() -> Void)? = nil; var onCloseStandalone: (() -> Void)? = nil; var reconnectSeq: Int = 0
    enum StreamMode: Equatable { case wsHEVC; case wsH264; case wsJPEG; case framePolling }
    @State private var coordinator = DesktopStageCoordinator(); @State private var accessibilityBannerDismissed = false; @State private var serverFlaggedSelfControl = false; @State private var showViewOnlyAlert = false; @State private var feedbackCount = 0; @State private var viewport = DesktopViewportState(); @State private var virtualCursor = DesktopVirtualCursorState(); @State private var stickyMods = DesktopStickyModifiers(); @State private var tapRipple: DesktopTapRipple? = nil; @State private var rippleClearTask: Task<Void, Never>? = nil; @State private var lastKeyboardClosedAt: Date = .distantPast; @State private var localHintText: String = ""; @State private var localHintTask: Task<Void, Never>? = nil; @State private var clipboardPullTask: Task<Void, Never>? = nil
    @State private var lastSyncedClipboardText: String = ""; @State private var lastSyncedClipboardImageHash: Int = 0; @State private var lastLocalPasteboardChangeCount: Int = -1; @State private var audioClient = DesktopAudioClient(); @State private var audioEnabled = false; @State private var relativeMouseMode = false; @State private var viewOnly = false; @State private var swapCmdCtrl = false; @State private var swapCmdCtrlUserOverridden = false; @State private var captureSystemShortcuts = false; @State private var showStatsHUD = false; @State private var isDrawerOpen = false; @State private var showInlineDiagnostics = false; @State private var exitConfirmArmed = false; @State private var exitArmResetTask: Task<Void, Never>? = nil; @AppStorage("pebble.desktop.edgeSide") private var edgeSideRaw = PebbleStageEdgeSide.trailing.rawValue; @State private var loupeState: DesktopPrecisionLoupeState? = nil; @State private var isFileDropTargeted = false; @State private var showFileTransferSheet = false; @State private var showFileImporter = false; @State private var remoteFiles: [DesktopRemoteFileItem] = []; @State private var filesLoading = false; @State private var fileTransferError = ""; @State private var fileUploading = false; @State private var downloadingFileName: String? = nil; @State private var capturingScreenshot = false; @State private var liveVirtualScreensByBase: [String: [DesktopMachineVirtualScreen]] = [:]; @State private var physicalDisplaysByBase: [String: [DesktopStageDisplayInfo]] = [:]; @State private var pendingPhysicalDisplayId: String = ""; @State private var virtualFallbackHandledTarget: String = ""; @StateObject private var softKeyboard = PebbleSoftKeyboardObserver(); @State private var directKeyboardFocused = false; @AppStorage("pebble.desktop.smartShortcutMap") private var smartShortcutMap = true; @AppStorage("pebble.desktop.autoSyncClipboard") private var autoSyncClipboard = true; @AppStorage("pebble.desktop.gestureMode") private var gestureModeRaw = DesktopGestureMode.platformDefault.rawValue; @AppStorage("pebble.desktop.keyRemapMode") private var keyRemapModeRaw = DesktopKeyRemapMode.auto.rawValue; @AppStorage("pebble.desktop.qualityPreset") private var qualityPresetRaw = DesktopQualityPreset.auto.rawValue; @AppStorage("pebble.desktop.targetFps") private var targetFps: Int = 0
    private var shouldShowSoftKeyboardAccessoryBar: Bool {
        PebbleSoftKeyboardGeometry.shouldShowAccessoryBar(
            isTouchPlatform: platformIsTouch,
            isTabActive: isActive,
            isReadOnly: inputReadOnly,
            isSceneActive: scenePhase == .active,
            isSoftKeyboardVisible: softKeyboard.isVisible,
            isInputFocused: directKeyboardFocused || draftFocused
        )
    }
    private func dismissSoftKeyboardState(dismissSystemKeyboard: Bool = false) {
        let wasActive = showText || draftFocused || directKeyboardFocused
        if showText { showText = false }
        if draftFocused { draftFocused = false }
        if directKeyboardFocused { directKeyboardFocused = false }
        if wasActive {
            stickyMods.reset()
            lastKeyboardClosedAt = Date()
        }
        if dismissSystemKeyboard {
            hubDismissKeyboard()
        }
    }
    private var gestureMode: DesktopGestureMode { DesktopGestureMode(rawValue: gestureModeRaw) ?? DesktopGestureMode.platformDefault }
    private var keyRemapMode: DesktopKeyRemapMode { DesktopKeyRemapMode(rawValue: keyRemapModeRaw) ?? (smartShortcutMap ? .auto : .raw) }
    private var effectiveKeyRemapMode: DesktopKeyRemapMode { if swapCmdCtrl { return .swapCmdCtrl }; return keyRemapMode == .swapCmdCtrl ? .raw : keyRemapMode }
    private var shouldSuppressStandaloneCommand: Bool { DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: !platformIsTouch, remotePlatform: controlClient.platform, mode: effectiveKeyRemapMode) }; private var controlClientSelfControlForTarget: Bool { controlClient.isRunningForTarget == target && controlClient.selfControl }; private var effectiveSelfControl: Bool { isSelfControl || serverFlaggedSelfControl || controlClientSelfControlForTarget || coordinator.fsm.lastErrorCode == "self_control_blocked" }; private var inputReadOnly: Bool { effectiveSelfControl || viewOnly || !controlClient.inputEnabled }; private var firstOtherTarget: DesktopTarget? { otherTargets.first }; private var controlClient: DesktopControlClient { hub.desktopStream.controlClient }
    private var hasBoundTarget: Bool { guard let bid = resolvedBotId, let bound = hub.bot(for: bid)?.desktopTarget, !bound.isEmpty else { return false }; return true }
    private var activeTakeover: TakeoverRequest? {
        let selfHostId = hub.serverInfo?.hostId ?? ""
        return hub.takeovers.first { to in
            let matchedTask = to.taskId.flatMap { tid in
                (to.botId ?? resolvedBotId).flatMap { hub.task(for: tid, botId: $0) }
            }
            let toTarget = StageStateOps.resolveTakeoverTarget(takeover: to, task: matchedTask)
            return StageStateOps.matchesTakeoverTarget(toTarget, target, desktopTargets: hub.desktopTargets, selfHostId: selfHostId)
        }
    }
    private var activeStreamMode: StreamMode { switch coordinator.fsm.currentTier { case .v2HEVC, .v1HEVC: return .wsHEVC; case .v2H264, .v1H264: return .wsH264; case .v2JPEG: return .wsJPEG; case .degradedPolling: return .framePolling } }; private var showAccessibilityBanner: Bool { !effectiveSelfControl && controlClient.accessibilityDenied && !accessibilityBannerDismissed && coordinator.fsm.state != .blockedPermission }
    private func localizedControlHeldText(ownerName: String? = nil) -> String { let explicit = (ownerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let fromClient = controlClient.lastInputErrorOwnerName.trimmingCharacters(in: .whitespacesAndNewlines); let fromScreen = (controlClient.screenState?.ownerClientName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let effective = !explicit.isEmpty ? explicit : (!fromClient.isEmpty ? fromClient : fromScreen); if !effective.isEmpty { return hub.t("deskControlHeldBy", ["name": effective]) }; return hub.t("deskControlHeld") }; private var transientInputToastText: String { if effectiveSelfControl { return "" }; let code = controlClient.lastInputErrorCode; if code == "accessibility_denied" || code == "screen_recording_denied" { return "" }; if code == "control_held" { return localizedControlHeldText() }; if !code.isEmpty, let key = DesktopV2ErrorMapper.i18nKey(for: code) { return hub.t(key) }; return controlClient.lastInputErrorMessage.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var isFullscreenStage: Bool { fullscreenMode != .none }
    private var hasTopBanner: Bool { hub.activeDesktopTarget.temporary || activeTakeover != nil || showAccessibilityBanner }
    private var physicalTargets: [DesktopTarget] { DesktopTargetHelpers.filterPhysicalTargets(allTargets) }
    private var isVirtualTarget: Bool { DesktopTargetHelpers.isVirtualTarget(target) }
    private var activeVirtualSlot: String { DesktopTargetHelpers.extractVirtualSlot(target) }
    private var basePhysicalTarget: String {
        DesktopTargetHelpers.resolveBasePhysicalTarget(target, targets: physicalTargets, selfHostId: hub.serverInfo?.hostId ?? "")
    }
    private var activeVirtualScreens: [DesktopMachineVirtualScreen] {
        if let live = liveVirtualScreensByBase[basePhysicalTarget] {
            return DesktopTargetHelpers.filterActiveVirtualScreens(live)
        }
        let machine = DesktopTargetHelpers.findMachine(for: basePhysicalTarget, machines: hub.desktopMachines, selfHostId: hub.serverInfo?.hostId ?? "")
        return DesktopTargetHelpers.filterActiveVirtualScreens(machine?.virtualScreens)
    }
    private var effectivePhysicalDisplays: [DesktopStageDisplayInfo] {
        if !isVirtualTarget, !controlClient.displays.isEmpty {
            return controlClient.displays
        }
        if let cached = physicalDisplaysByBase[basePhysicalTarget], !cached.isEmpty {
            return cached
        }
        if isVirtualTarget {
            return [DesktopStageDisplayInfo(id: "__physical__", name: hub.t("deskPhysicalDisplay"), isPrimary: true)]
        }
        return []
    }
    private var hasMultipleScreens: Bool {
        (effectivePhysicalDisplays.count + activeVirtualScreens.count) > 1 || isVirtualTarget
    }
    private var currentUnifiedDisplaySelection: String {
        if isVirtualTarget {
            if let matched = activeVirtualScreens.first(where: { $0.id == target || ($0.slot ?? "") == activeVirtualSlot }) {
                return "virt:\(matched.id)"
            }
            return "virt:\(target)"
        }
        let activeId = controlClient.activeDisplayId.isEmpty
            ? (effectivePhysicalDisplays.first(where: \.isPrimary)?.id ?? effectivePhysicalDisplays.first?.id ?? "__physical__")
            : controlClient.activeDisplayId
        return "phys:\(activeId)"
    }
    private func formattedVirtualScreenLabel(_ vs: DesktopMachineVirtualScreen) -> String {
        let slotName = ((vs.slot?.isEmpty == false ? vs.slot : vs.name) ?? vs.id).trimmingCharacters(in: .whitespacesAndNewlines)
        let isFrozen = (vs.powerState ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "frozen"
        return hub.t(isFrozen ? "deskVirtualScreenFrozen" : "deskVirtualScreenRunning", ["name": slotName])
    }
    private func switchDesktopTarget(_ next: String) {
        if let onSelectTarget { onSelectTarget(next) } else { target = next }
    }
    private func selectPhysicalDisplay(_ displayId: String) {
        if !isVirtualTarget {
            if !displayId.isEmpty && displayId != "__physical__" {
                _ = controlClient.sendSwitchDisplay(displayId)
            }
            return
        }
        pendingPhysicalDisplayId = (displayId == "__physical__") ? "" : displayId
        switchDesktopTarget(basePhysicalTarget)
    }
    private func selectVirtualScreen(_ vs: DesktopMachineVirtualScreen) {
        pendingPhysicalDisplayId = ""
        guard vs.id != target else { return }
        switchDesktopTarget(vs.id)
    }
    private func handleVirtualScreenReleasedIfNeeded(for releasedTarget: String) {
        guard DesktopTargetHelpers.isVirtualTarget(releasedTarget), virtualFallbackHandledTarget != releasedTarget else { return }
        virtualFallbackHandledTarget = releasedTarget
        let fallbackBase = DesktopTargetHelpers.resolveBasePhysicalTarget(releasedTarget, targets: physicalTargets, selfHostId: hub.serverInfo?.hostId ?? "")
        pendingPhysicalDisplayId = ""
        switchDesktopTarget(fallbackBase)
        showLocalHint(hub.t("deskVirtualScreenReleasedFallback"))
    }
    private func applyUnifiedDisplaySelection(_ value: String) {
        if value.hasPrefix("virt:") {
            let vid = String(value.dropFirst(5))
            if let vs = activeVirtualScreens.first(where: { $0.id == vid }) {
                selectVirtualScreen(vs)
            }
            return
        }
        if value.hasPrefix("phys:") {
            selectPhysicalDisplay(String(value.dropFirst(5)))
        }
    }
    private var currentTargetDisplayName: String {
        if let found = physicalTargets.first(where: { $0.id == basePhysicalTarget }) {
            return hub.desktopTargetDisplayName(found)
        }
        if basePhysicalTarget == "local", !hub.selfDeviceDisplayName.isEmpty { return hub.selfDeviceDisplayName }
        return basePhysicalTarget.hasPrefix("host:") ? String(basePhysicalTarget.dropFirst(5)) : basePhysicalTarget
    }
    var body: some View {
        let canvas = ZStack(alignment: .bottom) {
            VStack(spacing: 0) {
                if hasTopBanner {
                    StageDesktopTopBannersView(
                        resolvedBotId: resolvedBotId,
                        activeTakeover: activeTakeover,
                        showAccessibilityBanner: showAccessibilityBanner,
                        fullscreenSafeInsets: fullscreenSafeInsets,
                        target: $target,
                        accessibilityBannerDismissed: $accessibilityBannerDismissed,
                        feedbackCount: $feedbackCount
                    )
                }
                stageView
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .ignoresSafeArea(.keyboard, edges: .bottom)
            if shouldShowSoftKeyboardAccessoryBar {
                desktopTextBar.environment(\.colorScheme, .dark).environment(\.palette, Palette.dark).padding(.leading, 12 + fullscreenSafeInsets.leading).padding(.trailing, 12 + fullscreenSafeInsets.trailing).padding(.top, 8).padding(.bottom, 8)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: softKeyboard.animationDuration), value: shouldShowSoftKeyboardAccessoryBar)
        .background(
            PebbleDirectKeyboardBridge(
                isActive: isActive && !inputReadOnly && scenePhase == .active && showText && draftFocused,
                onCommitText: { committed in
                    sendDirectText(committed)
                },
                onSpecialKey: { special in
                    switch special {
                    case "Backspace":
                        sendKeyWithSticky(key: "Backspace", code: "Backspace")
                    case "Enter", "Return":
                        sendKeyWithSticky(key: "Return", code: "Enter")
                    case "Tab":
                        sendKeyWithSticky(key: "Tab", code: "Tab")
                    default:
                        sendKeyWithSticky(key: special, code: special)
                    }
                },
                onKeyboardDismissed: {
                    DispatchQueue.main.async {
                        dismissSoftKeyboardState()
                    }
                },
                onEditingChanged: { focused in
                    DispatchQueue.main.async {
                        directKeyboardFocused = focused
                        if !focused && !softKeyboard.isVisible && (showText || draftFocused) {
                            dismissSoftKeyboardState()
                        }
                    }
                }
            )
            .frame(width: 1, height: 1)
            .allowsHitTesting(false)
        )
        .background(p.stage.ignoresSafeArea(edges: fullscreenMode != .none ? .all : .bottom)).hubIgnoreUndockedKeyboard().sensoryFeedback(.selection, trigger: feedbackCount).onChange(of: hub.activeDesktopTarget.target) { _, newTarget in
            guard !standalone, !hasBoundTarget, activeTakeover == nil else { return }
            let curClean = target.trimmingCharacters(in: .whitespacesAndNewlines)
            guard curClean.isEmpty || curClean.caseInsensitiveCompare("local") == .orderedSame else { return }
            let next = newTarget.isEmpty ? "local" : newTarget
            if target != next { target = next }
        }.onChange(of: target) { _, _ in
            accessibilityBannerDismissed = false; serverFlaggedSelfControl = false; showViewOnlyAlert = false
            virtualFallbackHandledTarget = ""
            viewport.reset()
            dismissSoftKeyboardState(dismissSystemKeyboard: true)
            relativeMouseMode = false
            captureSystemShortcuts = false
            swapCmdCtrlUserOverridden = false
            swapCmdCtrl = DesktopShortcutMapper.shouldAutoSwapCmdCtrl(remotePlatform: controlClient.platform)
            loupeState = nil
            audioClient.stop()
            clipboardPullTask?.cancel()
            clipboardPullTask = nil; lastSyncedClipboardText = ""; lastSyncedClipboardImageHash = 0
            lastLocalPasteboardChangeCount = -1
        }.onChange(of: isActive) { _, nowActive in
            if !nowActive {
                dismissSoftKeyboardState(dismissSystemKeyboard: true)
            }
        }.onChange(of: softKeyboard.isVisible) { wasVisible, nowVisible in
            if wasVisible && !nowVisible {
                dismissSoftKeyboardState()
            }
        }.onChange(of: controlClient.lastClipboardSeq) { _, _ in
            guard isActive, autoSyncClipboard else { return }
            if controlClient.lastClipboardMime.hasPrefix("image/"),
               !controlClient.lastClipboardImageBase64.isEmpty,
               let imgData = Data(base64Encoded: controlClient.lastClipboardImageBase64),
               !imgData.isEmpty {
                let h = imgData.hashValue
                guard h != lastSyncedClipboardImageHash else { return }
                lastSyncedClipboardImageHash = h
                desktopWriteClipboardPNGData(imgData)
                lastLocalPasteboardChangeCount = readClipboardChangeCount()
                return
            }
            let remoteText = controlClient.lastClipboardText; guard !remoteText.isEmpty, remoteText != lastSyncedClipboardText else { return }; lastSyncedClipboardText = remoteText
            copyToClipboard(remoteText)
            lastLocalPasteboardChangeCount = readClipboardChangeCount()
        }.onReceive(NotificationCenter.default.publisher(for: platformAppDidBecomeActiveNotification)) { _ in guard isActive, windowVisible, autoSyncClipboard else { return }; syncLocalClipboardToRemoteIfChanged(force: false) }.onChange(of: controlClient.lastAckEditableSeq) { _, _ in guard platformIsTouch, isActive, !inputReadOnly, controlClient.lastAckEditable, !showText, Date().timeIntervalSince(lastKeyboardClosedAt) >= 1.2 else { return }; showText = true; draftFocused = true }.onChange(of: showText) { _, next in if !next { stickyMods.reset(); lastKeyboardClosedAt = Date() } }.onChange(of: draft) { oldValue, newValue in guard stickyMods.hasAny, let hit = DesktopStickyModifiers.shortcutKeyFromTypedDelta(oldText: oldValue, newText: newValue) else { return }; draft = oldValue; sendKeyWithSticky(key: hit.key, code: hit.code) }
        .modifier(StageDesktopVirtualScreenSyncModifier(controlClient: controlClient, target: target, basePhysicalTarget: basePhysicalTarget, isVirtualTarget: isVirtualTarget, isActive: isActive, windowVisible: windowVisible, physicalDisplaysByBase: $physicalDisplaysByBase, liveVirtualScreensByBase: $liveVirtualScreensByBase, pendingPhysicalDisplayId: $pendingPhysicalDisplayId, onVirtualReleased: { handleVirtualScreenReleasedIfNeeded(for: $0) }))
        let canvasWithControl = canvas
            .modifier(StageDesktopCoordinatorSyncModifier(
                coordinator: coordinator,
                serverFlaggedSelfControl: $serverFlaggedSelfControl,
                streaming: $streaming,
                fallbackImage: $fallbackImage,
                onSyncBoundState: { syncBoundState() }
            ))
            .modifier(StageDesktopControlSyncModifier(
                controlClient: controlClient,
                coordinator: coordinator,
                target: target,
                isActive: isActive,
                desktopKeepalive: desktopKeepalive,
                autoSyncClipboard: autoSyncClipboard,
                swapCmdCtrlUserOverridden: swapCmdCtrlUserOverridden,
                qualityPresetRaw: qualityPresetRaw,
                targetFps: targetFps,
                serverFlaggedSelfControl: $serverFlaggedSelfControl,
                accessibilityBannerDismissed: $accessibilityBannerDismissed,
                swapCmdCtrl: $swapCmdCtrl,
                viewOnly: $viewOnly,
                relativeMouseMode: $relativeMouseMode,
                captureSystemShortcuts: $captureSystemShortcuts,
                loupeState: $loupeState,
                streaming: $streaming,
                onDismissSoftKeyboard: { dismissSoftKeyboardState(dismissSystemKeyboard: $0) },
                onSyncLocalClipboard: { syncLocalClipboardToRemoteIfChanged(force: $0) }
            ))
        let v2Supported = hub.supports("desktop.v2"); let v2HevcSupported = hub.supports("desktop.v2_hevc"); let v2RemoteVideoSupported = hub.supports("desktop.v2_remote_video"); let hostId = hub.serverInfo?.hostId ?? ""; let ctrlTaskKey = "ctrl-\(target)-\(reconnectSeq)-\(isActive)-\(desktopKeepalive)-\(v2Supported)-\(hub.baseURL)-\(hub.authToken)"; let videoTaskKey = "video-\(target)-\(reconnectSeq)-\(isActive)-\(desktopKeepalive)-\(v2Supported)-\(v2HevcSupported)-\(v2RemoteVideoSupported)-\(hostId)-\(hub.baseURL)"; let stateTaskKey = "state-\(target)-\(streaming)-\(isActive)-\(desktopKeepalive)-\(v2Supported)"; let audioTaskKey = "audio-\(target)-\(isActive)-\(desktopKeepalive)-\(desktopBackgroundPaused)-\(audioEnabled)-\(hub.baseURL)-\(hub.authToken)"
        let canvasWithTasks = canvasWithControl
            .task(id: ctrlTaskKey) {
                guard isActive, desktopKeepalive, hub.supports("desktop.v2"), let req = hub.makeDesktopV2ControlWSRequest(target: target) else { controlClient.disconnect(); return }
                controlClient.viewOnly = viewOnly
                controlClient.connect(request: req, target: target)
                if !swapCmdCtrlUserOverridden {
                    swapCmdCtrl = DesktopShortcutMapper.shouldAutoSwapCmdCtrl(remotePlatform: controlClient.platform)
                }
            }
            .task(id: audioTaskKey) {
                guard isActive, desktopKeepalive, !desktopBackgroundPaused, audioEnabled, let req = hub.makeDesktopV2AudioWSRequest(target: target) else {
                    await Task.yield()
                    guard !Task.isCancelled else { return }
                    audioClient.stop()
                    return
                }
                audioClient.start(request: req)
            }
            .task(id: videoTaskKey) {
                guard isActive, desktopKeepalive else { coordinator.disconnect(clearImage: false); return }
                if streaming { coordinator.open(hub: hub, target: target, viewOnly: effectiveSelfControl, preset: qualityPresetRaw, fps: targetFps) } else { coordinator.bind(hub: hub, target: target, viewOnly: effectiveSelfControl, preset: qualityPresetRaw, fps: targetFps); coordinator.pause() }
                syncBoundState()
            }
            .task(id: stateTaskKey) {
                guard isActive, desktopKeepalive, !hub.supports("desktop.v2") else { return }
                try? await Task.sleep(nanoseconds: 80_000_000)
                guard !Task.isCancelled, isActive, desktopKeepalive else { return }; await pollV1State()
            }
            .onDisappear {
                showViewOnlyAlert = false
                relativeMouseMode = false
                captureSystemShortcuts = false
                dismissSoftKeyboardState(dismissSystemKeyboard: true)
                loupeState = nil
                rippleClearTask?.cancel()
                localHintTask?.cancel()
                viewport.reset()
                coordinator.disconnect(clearImage: false, deferred: true)
                let ctrl = controlClient
                let audio = audioClient
                Task { @MainActor in
                    await Task.yield()
                    audio.stop()
                    ctrl.disconnect()
                }
            }
        canvasWithTasks
            .alert(hub.t("deskSelfControlTitle"), isPresented: $showViewOnlyAlert) {
                if let other = firstOtherTarget { let otherName = (other.name?.isEmpty == false ? other.name! : other.id); Button(hub.t("deskSelfControlSwitchBtn", ["name": otherName])) { onSelectTarget?(other.id) } }
                Button(hub.t("deskSelfControlGotIt"), role: .cancel) {}
            } message: { Text(hub.t("deskSelfControlDesc")) }
            .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                if case .success(let urls) = result {
                    uploadFileURLs(urls)
                }
            }
            .sheet(isPresented: $showFileTransferSheet) {
                fileTransferSheetView
                    .hubSheetFrame(width: 520, height: 560)
            }
    }
    private var stageView: some View {
        GeometryReader { geo in
            let state = coordinator.fsm.state; let isPolling = (state == .degradedPolling || coordinator.fsm.currentTier.isPolling); let previewImage = hub.desktopStream.cachedPreviewImage(for: target) ?? coordinator.fallbackImage; let hasInstantPreview = streamCtrl.showingCachedPreview || previewImage != nil; let elapsedConnectSec = coordinator.connectDiagnostics?.elapsedSec ?? 0; let showingInstantPreview = (state == .connecting || state == .waitingFirstFrame) && hasInstantPreview && elapsedConnectSec < 2.5; let showCenterOverlay = shouldShowCenterOverlay(for: state, showingInstantPreview: showingInstantPreview); let overlayHasCTA = state.hasActiveOverlayCTA; let isFrameRevealed = (state == .streaming || state == .reconnecting || state == .paused || showingInstantPreview || (state == .degradedPolling && coordinator.fallbackImage != nil))
            let hasInteractiveTopLeading = showStatsHUD || (viewOnly && !effectiveSelfControl)
            let touchExcludedRects = DesktopTouchHitTestExclusion.excludedRects(
                canvasSize: geo.size,
                safeInsets: fullscreenSafeInsets,
                isFullscreenStage: isFullscreenStage,
                hasTopBanner: hasTopBanner,
                isZoomed: viewport.isTransformed,
                zoomBadgeOnLeadingEdge: edgeSide == .trailing,
                showCompactPill: platformIsTouch && isFullscreenStage,
                isReconnecting: state == .reconnecting,
                showText: shouldShowSoftKeyboardAccessoryBar,
                hasInteractiveTopLeadingBanner: hasInteractiveTopLeading,
                showBothTopLeadingBanners: showStatsHUD && (viewOnly || effectiveSelfControl)
            )
            ZStack {
                p.stage
                HubDesktopStageSurface(controller: streamCtrl, isActive: isActive, readOnly: inputReadOnly, captureShortcuts: captureShortcuts && !inputReadOnly, captureSystemShortcuts: captureSystemShortcuts && !inputReadOnly, suppressStandaloneCommand: shouldSuppressStandaloneCommand && !inputReadOnly, remoteCursorShape: controlClient.remoteCursorShape, gestureMode: gestureMode, relativeMouseMode: relativeMouseMode && !inputReadOnly, inputResetSeq: controlClient.inputResetSeq, onRelativeMouseModeChange: { next in relativeMouseMode = next }, onLoupeChange: { next in loupeState = next }, isFramePolling: isPolling, fallbackImage: coordinator.fallbackImage, previewImage: previewImage, isShowingPreviewOnly: showingInstantPreview, boxSize: geo.size, imageSize: currentImageSize(), viewport: $viewport, pointerMode: pointerMode, virtualCursor: $virtualCursor, mapPoint: { pt, size, clamp in map(pt, in: size, clamp: clamp) }, mapNormalizedPoint: { nx, ny in mapNormalized(nx: nx, ny: ny) }, onInput: { send($0) }, onBlur: { controlClient.sendBlur() }, onFocus: { if autoSyncClipboard && !inputReadOnly { syncLocalClipboardToRemoteIfChanged(force: false) } }, onReadOnlyTap: { if effectiveSelfControl { showViewOnlyAlert = true } }, readOnlyLabel: effectiveSelfControl ? hub.t("deskSelfControlTitle") : (viewOnly ? hub.t("deskViewOnlyBadge") : nil), onTapFeedback: { pt, isRight in showTapRipple(at: pt, isRightClick: isRight) }, keyboardBottomInset: KeyboardDockGeometry.effectiveDesktopKeyboardBottomInset(showAccessoryBar: shouldShowSoftKeyboardAccessoryBar, isDockedFullWidth: KeyboardDockGeometry.currentIsDockedFullWidth, softKeyboardVisibleHeight: softKeyboard.visibleHeight), excludedHitRects: touchExcludedRects, onThreeFingerTap: { feedbackCount += 1; platformTriggerDesktopHaptic(.selection); isDrawerOpen.toggle() })
                    .scaleEffect((isFrameRevealed || reduceMotion) ? 1.0 : 0.975)
                    .opacity(isFrameRevealed ? 1.0 : 0.0)
                    .allowsHitTesting(isFrameRevealed)
                    .animation(PebbleMotion.resolved(PebbleMotion.sheet, reduceMotion: reduceMotion), value: isFrameRevealed)
                if platformIsTouch && pointerMode == .trackpad && !inputReadOnly && !showCenterOverlay, let imgSize = currentImageSize(), let cursorPt = virtualCursor.screenPoint(in: geo.size, imageSize: imgSize, viewport: viewport) { DesktopVirtualCursorOverlay(point: cursorPt, dragging: virtualCursor.dragging) }
                if platformIsTouch, let loupe = loupeState, !inputReadOnly, !showCenterOverlay { DesktopPrecisionLoupeOverlay(state: loupe, boxSize: geo.size) }
                if isFileDropTargeted && !inputReadOnly {
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .strokeBorder(p.accent, style: StrokeStyle(lineWidth: 2.5, dash: [8, 6]))
                        .background(p.accent.opacity(0.10))
                        .overlay {
                            Label(hub.t("deskDropFilesHere"), systemImage: "arrow.up.doc")
                                .font(AppFont.font(.cardTitle, weight: .semibold))
                                .foregroundStyle(p.stageText)
                                .padding(.horizontal, 16)
                                .padding(.vertical, 10)
                                .background(p.stagePill.opacity(0.92), in: Capsule())
                        }
                        .padding(12)
                        .allowsHitTesting(false)
                }
                if let ripple = tapRipple { DesktopTapRippleOverlay(ripple: ripple).id(ripple.id) }; if state == .paused { Color.black.opacity(0.45).allowsHitTesting(false) }; if showCenterOverlay { ScrollView(.vertical, showsIndicators: false) { centerStateOverlay(for: state).frame(maxWidth: .infinity, minHeight: max(0, geo.size.height - fullscreenSafeInsets.top - fullscreenSafeInsets.bottom)) }.scrollBounceBehavior(.basedOnSize).padding(fullscreenSafeInsets).environment(\.colorScheme, .dark).frame(maxWidth: .infinity, maxHeight: .infinity).allowsHitTesting(overlayHasCTA) }
                if state == .reconnecting {
                    VStack {
                        Spacer()
                        HStack(spacing: 10) {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                                .tint(p.stageText)
                            Text(hub.t("deskStateReconnecting")).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.stageText)
                            Button(hub.t("retry")) { feedbackCount += 1; streaming = true; coordinator.manualRetry() }.buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .tint(p.stageText)
                        }.padding(.horizontal, 14).padding(.vertical, 8).background(p.stagePill.opacity(0.92), in: Capsule()).padding(.horizontal, 14 + max(fullscreenSafeInsets.leading, fullscreenSafeInsets.trailing)).padding(.bottom, 14 + (shouldShowSoftKeyboardAccessoryBar ? 0 : fullscreenSafeInsets.bottom))
                    }.environment(\.colorScheme, .dark)
                } else if showingInstantPreview {
                    VStack {
                        Spacer()
                        HStack(spacing: 8) {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                                .tint(p.stageText)
                            Text(state == .waitingFirstFrame ? hub.t("deskStateWaitingFrame") : hub.t("deskStateConnecting"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.stageText)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                        .background(p.stagePill.opacity(0.88), in: Capsule())
                        .padding(.horizontal, 14 + max(fullscreenSafeInsets.leading, fullscreenSafeInsets.trailing))
                        .padding(.bottom, 14 + (shouldShowSoftKeyboardAccessoryBar ? 0 : fullscreenSafeInsets.bottom))
                    }
                    .environment(\.colorScheme, .dark)
                    .allowsHitTesting(false)
                } else if (!localHintText.isEmpty || !transientInputToastText.isEmpty) && (state == .streaming || state == .degradedPolling) { let toastMsg = !localHintText.isEmpty ? localHintText : transientInputToastText; VStack { Spacer(); Text(toastMsg).font(AppFont.font(.secondary)).foregroundStyle(p.stageText).padding(.horizontal, 12).padding(.vertical, 6).background(p.stagePill.opacity(0.92), in: Capsule()).padding(.horizontal, 10 + max(fullscreenSafeInsets.leading, fullscreenSafeInsets.trailing)).padding(.bottom, 10 + (shouldShowSoftKeyboardAccessoryBar ? 0 : fullscreenSafeInsets.bottom)) }.allowsHitTesting(false) }
                if isFullscreenStage {
                    fullscreenStageChrome(boxSize: geo.size, state: state, isPolling: isPolling)
                        .padding(.top, hasTopBanner ? 0 : fullscreenSafeInsets.top)
                        .padding(.leading, fullscreenSafeInsets.leading)
                        .padding(.trailing, fullscreenSafeInsets.trailing)
                        .padding(.bottom, (state == .reconnecting ? 58 : 0) + (shouldShowSoftKeyboardAccessoryBar ? 0 : fullscreenSafeInsets.bottom))
                        .zIndex(50)
                }
            }.onChange(of: geo.size) { oldSize, newSize in guard newSize.width > 0, newSize.height > 0 else { return }; if oldSize.width > 0, oldSize.height > 0 { let wasLandscape = oldSize.width > oldSize.height; let isLandscape = newSize.width > newSize.height; if wasLandscape != isLandscape { viewport.reset() } else if viewport.isZoomed { viewport = viewport.clamped(boxSize: newSize, imageSize: currentImageSize()) } } }
            .overlay(alignment: .topLeading) {
                if !isFullscreenStage {
                    VStack(alignment: .leading, spacing: 6) {
                        if showStatsHUD {
                            DesktopLiveInfoPanel(sessionState: state, streamMode: activeStreamMode, isPolling: isPolling, isSelfControl: effectiveSelfControl || viewOnly, coordinator: coordinator, streamCtrl: streamCtrl, controlClient: controlClient)
                        }
                        if viewOnly || effectiveSelfControl {
                            HStack(spacing: 8) {
                                Image(systemName: "eye")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .accessibilityHidden(true)
                                Text(
                                    (!effectiveSelfControl && controlClient.controlTakenOver)
                                        ? hub.t("deskViewOnlyTakenOver")
                                        : hub.t("deskViewOnlyBadge")
                                )
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .lineLimit(2)
                                if !effectiveSelfControl {
                                    Button {
                                        viewOnly = false
                                        controlClient.sendTakeOverControl()
                                    } label: {
                                        Text(hub.t("deskTakeOverControl"))
                                            .font(AppFont.font(.caption, weight: .semibold))
                                    }
                                    .buttonStyle(.borderedProminent)
                                    .tint(p.accent)
                                    .hubProminentForeground()
                                    .controlSize(platformControlSize)
                                }
                            }
                            .foregroundStyle(p.stageText)
                            .padding(.leading, 10)
                            .padding(.trailing, effectiveSelfControl ? 10 : 6)
                            .padding(.vertical, 5)
                            .background(Capsule().fill(p.stagePill.opacity(0.88)))
                            .overlay(Capsule().strokeBorder(p.stageText.opacity(0.12), lineWidth: 0.5).allowsHitTesting(false))
                            .environment(\.colorScheme, .dark)
                            .allowsHitTesting(!effectiveSelfControl)
                        }
                    }
                    .padding(.top, 10 + (hasTopBanner ? 0 : fullscreenSafeInsets.top))
                    .padding(.leading, 14 + fullscreenSafeInsets.leading)
                }
            }
            .overlay(alignment: geo.size.width < 540 ? .bottom : .bottomTrailing) {
                if !isFullscreenStage {
                    let isCompactBar = geo.size.width < 540
                    desktopFloatingBar(boxSize: geo.size)
                        .padding(.leading, isCompactBar ? max(12, fullscreenSafeInsets.leading) : 14)
                        .padding(.trailing, isCompactBar ? max(12, fullscreenSafeInsets.trailing) : (14 + fullscreenSafeInsets.trailing))
                        .padding(.bottom, (state == .reconnecting ? 72 : 14) + (shouldShowSoftKeyboardAccessoryBar ? 0 : fullscreenSafeInsets.bottom))
                }
            }
            .onDrop(of: [.fileURL], isTargeted: $isFileDropTargeted) { providers in
                guard !inputReadOnly else { return false }
                handleDroppedFileProviders(providers)
                return true
            }
        }
    }
    private func shouldShowCenterOverlay(for state: DesktopSessionState, showingInstantPreview: Bool = false) -> Bool { switch state { case .connecting, .waitingFirstFrame: return !showingInstantPreview; case .paused, .blockedPermission, .error: return true; case .degradedPolling: return coordinator.fallbackImage == nil; case .disconnected, .streaming, .reconnecting: return false } }
    @ViewBuilder private func centerStateOverlay(for state: DesktopSessionState) -> some View {
        switch state {
        case .connecting, .degradedPolling, .waitingFirstFrame:
            let phase = PebbleConnectPhase.forSessionState(
                isStreaming: false,
                isWaitingFirstFrame: state == .waitingFirstFrame,
                isReconnecting: false
            )
            let label = state == .waitingFirstFrame ? hub.t("deskStateWaitingFrame") : hub.t("deskStateConnecting")
            let diag = coordinator.connectDiagnostics
            let canSwitchCompat = coordinator.fsm.currentTier != .degradedPolling
            PebbleConnectProgressView(
                phase: phase,
                label: label,
                accentColor: p.stageAccent,
                inkColor: p.stageText,
                muteColor: p.stageMute,
                readyColor: p.sageInk,
                diagnostics: diag,
                onRetry: {
                    feedbackCount += 1
                    streaming = true
                    coordinator.manualRetry()
                },
                onCompatMode: canSwitchCompat ? {
                    feedbackCount += 1
                    streaming = true
                    coordinator.switchCompat()
                } : nil,
                onCopyDiagnostics: diag.map { snapshot in
                    {
                        feedbackCount += 1
                        copyToClipboard(snapshot.diagnosticSummaryText)
                    }
                }
            ).padding(20)
        case .paused:
            VStack(spacing: 12) {
                Text(hub.t("deskStatePaused")).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.stageText)
                Button(hub.t("connect")) {
                    feedbackCount += 1; streaming = true
                    coordinator.resume()
                }.buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(p.stageText).hubProminentForeground(activeForeground: p.stage)
            }.padding(20).background(p.stagePill.opacity(0.88), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        case .blockedPermission:
            VStack(spacing: 12) {
                HubEmptyIcon("lock.shield").foregroundStyle(p.stageText)
                Text(hub.t("deskScreenRecordingDenied")).font(AppFont.font(.body)).foregroundStyle(p.stageText).multilineTextAlignment(.center).frame(maxWidth: 420)
                if !platformSupportsAppRelaunch { Text(hub.t("deskRestartToApplyPerm")).font(AppFont.font(.secondary)).foregroundStyle(p.stageMute).multilineTextAlignment(.center) }
                FlowLayout(spacing: 8) {
                    Button(hub.t("deskPermOpenSettings")) {
                        feedbackCount += 1
                        platformOpenDesktopPrivacySettings(permission: "screen_recording", hub: hub, target: target)
                    }.buttonStyle(.borderedProminent)
                    .controlSize(platformControlSize)
                    .tint(p.stageText).hubProminentForeground(activeForeground: p.stage)
                    if platformSupportsAppRelaunch {
                        Button(hub.t("deskRestartToApplyPerm")) {
                            feedbackCount += 1
                            platformRelaunchPebbleApp()
                        }.buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .tint(p.stageText)
                    }
                    Button(hub.t("retry")) {
                        feedbackCount += 1; streaming = true
                        coordinator.manualRetry()
                    }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .tint(p.stageText)
                }
            }.padding(24).background(p.stagePill.opacity(0.92), in: RoundedRectangle(cornerRadius: 16, style: .continuous)).padding(20)
        case .error:
            let errMessage = localizedErrorText(); let errCode = coordinator.fsm.lastErrorCode; let isLocked = errCode == "screen_locked"; let isDisplayAsleep = errCode == "display_asleep"; let canSwitchCompat = !DesktopV2ErrorMapper.isTerminalTargetError(errCode) && coordinator.fsm.currentTier != .degradedPolling; let isAsleep = coordinator.lastTargetState == "frozen" || coordinator.lastTargetState == "stopped"
            let errIcon = isLocked ? "lock.fill" : (isDisplayAsleep || isAsleep ? "moon.zzz.fill" : "exclamationmark.triangle")
            VStack(spacing: 12) {
                HubEmptyIcon(errIcon).foregroundStyle(p.stageMute)
                Text(errMessage).font(AppFont.font(.body)).foregroundStyle(p.stageText).multilineTextAlignment(.center).frame(maxWidth: 420)
                FlowLayout(spacing: 8) {
                    Button(hub.t("retry")) {
                        feedbackCount += 1; streaming = true
                        coordinator.manualRetry()
                    }.buttonStyle(.borderedProminent)
                    .controlSize(platformControlSize)
                    .tint(p.stageText).hubProminentForeground(activeForeground: p.stage)
                    if isAsleep {
                        Button(hub.t("stageScreenWake")) {
                            feedbackCount += 1
                            Task { streaming = true; await coordinator.wakeAndRetry() }
                        }.buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .tint(p.stageText).disabled(coordinator.wakingTarget)
                    }
                    if canSwitchCompat {
                        Button(hub.t("deskSwitchCompat")) {
                            feedbackCount += 1; streaming = true
                            coordinator.switchCompat()
                        }.buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .tint(p.stageText)
                    }
                }
            }.padding(24).background(p.stagePill.opacity(0.92), in: RoundedRectangle(cornerRadius: 16, style: .continuous)).padding(20)
        case .disconnected, .streaming, .reconnecting: EmptyView()
        }
    }
    private func localizedErrorText() -> String { let code = coordinator.fsm.lastErrorCode; if code == "control_held" { return localizedControlHeldText() }; if !code.isEmpty, let key = DesktopV2ErrorMapper.i18nKey(for: code) { return hub.t(key) }; if !coordinator.fsm.lastErrorMessage.isEmpty { return coordinator.fsm.lastErrorMessage }; return hub.t("connFailed") }; private func syncBoundState() { let nextState = coordinator.fsm.state; if sessionState != nextState { sessionState = nextState }; let nextMode = activeStreamMode; if streamMode != nextMode { streamMode = nextMode }; if nextState == .error || nextState == .blockedPermission { let msg = localizedErrorText(); if error != msg { error = msg } } else if !error.isEmpty { error = "" } }
    private var edgeSide: PebbleStageEdgeSide { PebbleStageEdgeSide(rawValue: edgeSideRaw) ?? .trailing }

    @ViewBuilder private func fullscreenStageChrome(boxSize: CGSize, state: DesktopSessionState, isPolling: Bool) -> some View {
        let canSwitchTarget = physicalTargets.count > 1 || (standalone && onOpenAllScreens != nil)
        let statusTone: PebbleStageStatusTone = {
            if viewOnly || effectiveSelfControl { return .alert }
            switch state {
            case .error, .blockedPermission, .disconnected: return .offline
            case .connecting, .waitingFirstFrame, .reconnecting: return .connecting
            case .streaming, .paused, .degradedPolling: return .connected
            }
        }()

        PebbleStageChromeLayout(
            isZoomed: viewport.isTransformed,
            zoomScale: viewport.scale,
            onResetZoom: {
                feedbackCount += 1
                platformTriggerDesktopHaptic(.selection)
                viewport.reset()
            },
            isDrawerOpen: $isDrawerOpen,
            edgeSide: edgeSide,
            statusTone: statusTone,
            accentColor: p.sageInk,
            inkColor: p.stageText,
            openControlsLabel: hub.t("deskOpenControls"),
            closeControlsLabel: hub.t("close"),
            resetZoomLabel: hub.t("deskResetZoom"),
            healthProvider: {
                let st = coordinator.fsm.state
                let connState: String = {
                    switch st {
                    case .streaming, .paused: return "streaming"
                    case .degradedPolling: return "degraded_polling"
                    case .reconnecting: return "reconnecting"
                    case .connecting, .waitingFirstFrame: return "connecting"
                    case .error, .blockedPermission: return "error"
                    case .disconnected: return "disconnected"
                    }
                }()
                let effectiveFps = isPolling ? Double(coordinator.frameFps) : Double(streamCtrl.fps)
                let effectiveRtt = Double(controlClient.rttMs ?? streamCtrl.rttMs ?? 0)
                let effectiveBitrate = Double(isPolling ? coordinator.frameBitrateKbps : streamCtrl.liveBitrateKbps)
                let effectiveDrops = isPolling ? 0 : Int(streamCtrl.totalDroppedFramesCount)
                let codecText: String = {
                    switch activeStreamMode {
                    case .wsHEVC: return "HEVC"
                    case .wsH264: return "H.264"
                    case .wsJPEG: return "JPEG"
                    case .framePolling: return "HTTP"
                    }
                }()
                return PebbleDesktopHealthMetrics(
                    connectionState: connState,
                    fps: effectiveFps,
                    rttMs: effectiveRtt,
                    bitrateKbps: effectiveBitrate,
                    totalDroppedFrames: effectiveDrops,
                    stallGapMs: 0,
                    codecLabel: isPolling ? "HTTP" : codecText,
                    isIdleFrame: false,
                    isLowQuality: qualityPresetRaw == DesktopQualityPreset.low.rawValue
                )
            },
            onLowerQuality: {
                qualityPresetRaw = DesktopQualityPreset.low.rawValue
                targetFps = 30
            },
            onRefreshStream: {
                refreshVideoStream()
            },
            compactTopPill: PebbleStageCompactTopPillConfig(
                fpsText: (state == .streaming || state == .degradedPolling)
                    ? "\(isPolling ? coordinator.frameFps : Int(streamCtrl.fps)) fps"
                    : nil,
                isKeyboardActive: shouldShowSoftKeyboardAccessoryBar,
                backLabel: standalone ? hub.t("closeDesktop") : (isFullscreenStage ? hub.t("deskExitFullscreen") : hub.t("close")),
                keyboardLabel: hub.t("aaInput"),
                menuLabel: hub.t("deskOpenControls"),
                onBack: {
                    Task { @MainActor in
                        feedbackCount += 1
                        if let onCloseStandalone {
                            onCloseStandalone()
                        } else if fullscreenMode == .display, let onToggleDisplayFullscreen {
                            onToggleDisplayFullscreen()
                        } else if fullscreenMode != .none, let onTogglePageFullscreen {
                            onTogglePageFullscreen()
                        } else {
                            isDrawerOpen = true
                        }
                    }
                },
                onToggleKeyboard: {
                    Task { @MainActor in
                        if !inputReadOnly {
                            feedbackCount += 1
                            if shouldShowSoftKeyboardAccessoryBar || showText || draftFocused {
                                dismissSoftKeyboardState(dismissSystemKeyboard: true)
                            } else {
                                showText = true
                                draftFocused = true
                            }
                        }
                    }
                },
                onOpenMenu: {
                    Task { @MainActor in
                        feedbackCount += 1
                        isDrawerOpen.toggle()
                    }
                }
            ),
            isKeyboardOpen: shouldShowSoftKeyboardAccessoryBar,
            onEdgeSideChange: { next in
                edgeSideRaw = next.rawValue
            },
            onLongPressPill: {
                if !inputReadOnly {
                    feedbackCount += 1
                    showText = true
                    draftFocused = true
                }
            },
            topBanner: {
                if showStatsHUD || viewOnly || effectiveSelfControl {
                    HStack {
                        VStack(alignment: .leading, spacing: 6) {
                            if showStatsHUD {
                                DesktopLiveInfoPanel(sessionState: state, streamMode: activeStreamMode, isPolling: isPolling, isSelfControl: effectiveSelfControl || viewOnly, coordinator: coordinator, streamCtrl: streamCtrl, controlClient: controlClient)
                            }
                            if viewOnly || effectiveSelfControl {
                                HStack(spacing: 5) {
                                    Image(systemName: "eye")
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .accessibilityHidden(true)
                                    Text(hub.t("deskViewOnlyBadge"))
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .lineLimit(1)
                                }
                                .foregroundStyle(p.stageText)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .pebbleStageGlassCapsule()
                                .allowsHitTesting(false)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                }
            },
            drawerContent: { _ in
                let exitLabel = standalone ? hub.t("closeDesktop") : hub.t("deskExitFullscreen")

                HubSheetScaffold(
                    title: currentTargetDisplayName,
                    closeTitle: hub.t("close"),
                    onClose: {
                        feedbackCount += 1
                        isDrawerOpen = false
                    },
                    actionTitle: hub.t("deskRefreshStream"),
                    onAction: {
                        feedbackCount += 1
                        refreshVideoStream()
                        isDrawerOpen = false
                    }
                ) {
                    Form {
                        DesktopDrawerDiagnosticsSection(
                            streamMode: activeStreamMode,
                            isPolling: isPolling,
                            coordinator: coordinator,
                            streamCtrl: streamCtrl,
                            controlClient: controlClient,
                            isExpanded: $showInlineDiagnostics
                        )

                        if canSwitchTarget {
                            Section(hub.t("botDesktopTarget")) {
                                Picker(hub.t("botDesktopTarget"), selection: Binding(
                                    get: { basePhysicalTarget },
                                    set: { next in
                                        feedbackCount += 1
                                        pendingPhysicalDisplayId = ""
                                        switchDesktopTarget(next)
                                    }
                                )) {
                                    ForEach(physicalTargets) { tr in
                                        let base = hub.desktopTargetDisplayName(tr)
                                        let lbl = hub.isSelfControlDesktopTarget(tr.id)
                                            ? "\(base) (\(hub.t("deskSelfControlTag")))"
                                            : base
                                        Text(lbl).tag(tr.id)
                                    }
                                }
                                .labelsHidden()
                                .accessibilityIdentifier(standalone ? "standalone.desktop.targets" : "stage.desktop.targets")

                                if standalone, let onOpenAllScreens {
                                    Button {
                                        feedbackCount += 1
                                        isDrawerOpen = false
                                        onOpenAllScreens()
                                    } label: {
                                        Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2")
                                    }
                                }
                            }
                        }

                        if !inputReadOnly {
                            DesktopDrawerRemoteSpacesSection(
                                onAction: { action in
                                    feedbackCount += 1
                                    send(DesktopGestureEventBuilder.systemAction(action))
                                }
                            )
                        }

                        Section(hub.t("deskControlCenter")) {
                            if !inputReadOnly {
                                Toggle(isOn: Binding(
                                    get: { shouldShowSoftKeyboardAccessoryBar },
                                    set: { next in
                                        feedbackCount += 1
                                        if next {
                                            showText = true
                                            draftFocused = true
                                            isDrawerOpen = false
                                        } else {
                                            dismissSoftKeyboardState(dismissSystemKeyboard: true)
                                        }
                                    }
                                )) {
                                    Label(hub.t("aaInput"), systemImage: shouldShowSoftKeyboardAccessoryBar ? "keyboard.chevron.compact.down" : "keyboard")
                                }
                            }

                            if !inputReadOnly && platformIsTouch {
                                Toggle(isOn: Binding(
                                    get: { pointerMode == .trackpad },
                                    set: { useTrackpad in
                                        feedbackCount += 1
                                        let next: DesktopPointerMode = useTrackpad ? .trackpad : .directTouch
                                        pointerMode = next
                                        next.persist()
                                    }
                                )) {
                                    Label(
                                        pointerMode == .trackpad ? hub.t("deskInputTrackpad") : hub.t("deskInputDirectTouch"),
                                        systemImage: pointerMode == .trackpad ? "rectangle.and.hand.point.up.left.filled" : "hand.tap"
                                    )
                                }
                            } else if !inputReadOnly && !platformIsTouch && platformSupportsCaptureShortcuts {
                                Toggle(isOn: Binding(
                                    get: { captureSystemShortcuts },
                                    set: { next in
                                        feedbackCount += 1
                                        captureSystemShortcuts = next
                                    }
                                )) {
                                    Label(hub.t("deskCaptureSystemShortcuts"), systemImage: captureSystemShortcuts ? "command.square.fill" : "command.square")
                                }
                            }

                            Toggle(isOn: Binding(
                                get: { audioEnabled },
                                set: { next in
                                    feedbackCount += 1
                                    audioEnabled = next
                                }
                            )) {
                                Label(
                                    hub.t("deskRemoteAudio"),
                                    systemImage: audioEnabled ? "speaker.wave.2.fill" : "speaker.slash"
                                )
                            }

                            Toggle(isOn: Binding(
                                get: { !streaming },
                                set: { paused in
                                    feedbackCount += 1
                                    streaming = !paused
                                }
                            )) {
                                Label(
                                    hub.t("deskPauseStream"),
                                    systemImage: streaming ? "pause.circle" : "pause.circle.fill"
                                )
                            }
                        }

                        Section(hub.t("deskQualityPreset")) {
                            HubOptionGrid(
                                selection: $qualityPresetRaw,
                                options: DesktopQualityPreset.allCases.map { ($0.rawValue, hub.t($0.i18nKey)) },
                                columns: 2
                            ) { _ in
                                feedbackCount += 1
                            }
                            .padding(.vertical, 2)

                            if hasMultipleScreens {
                                Picker(hub.t("deskSwitchDisplay"), selection: Binding(
                                    get: { currentUnifiedDisplaySelection },
                                    set: { next in
                                        feedbackCount += 1
                                        applyUnifiedDisplaySelection(next)
                                    }
                                )) {
                                    ForEach(effectivePhysicalDisplays) { disp in
                                        Text(disp.displayLabel).tag("phys:\(disp.id)")
                                    }
                                    ForEach(activeVirtualScreens) { vs in
                                        Text(formattedVirtualScreenLabel(vs)).tag("virt:\(vs.id)")
                                    }
                                }
                            }

                            VStack(alignment: .leading, spacing: 8) {
                                Text(hub.t("deskKeyRemap"))
                                    .font(AppFont.font(.body))
                                    .foregroundStyle(p.text)
                                HubOptionGrid(
                                    selection: $keyRemapModeRaw,
                                    options: [
                                        (DesktopKeyRemapMode.auto.rawValue, hub.t("deskKeyRemapAuto")),
                                        (DesktopKeyRemapMode.swapCmdCtrl.rawValue, hub.t("deskKeyRemapSwap")),
                                        (DesktopKeyRemapMode.raw.rawValue, hub.t("deskKeyRemapRaw")),
                                    ],
                                    columns: 2
                                ) { _ in
                                    feedbackCount += 1
                                }
                            }
                            .padding(.vertical, 2)
                        }

                        Section {
                            Toggle(isOn: Binding(
                                get: { viewOnly },
                                set: { next in
                                    feedbackCount += 1
                                    viewOnly = next
                                }
                            )) {
                                Label(hub.t("deskViewOnlyBadge"), systemImage: viewOnly ? "lock.fill" : "hand.draw")
                            }

                            if standalone && platformSupportsDisplayFullscreen {
                                let displayActive = fullscreenMode == .display
                                Button {
                                    feedbackCount += 1
                                    onToggleDisplayFullscreen?()
                                } label: {
                                    Label(
                                        displayActive ? hub.t("deskExitDisplayFullscreen") : hub.t("deskDisplayFullscreen"),
                                        systemImage: displayActive ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right"
                                    )
                                }
                            }

                            Button {
                                feedbackCount += 1
                                isDrawerOpen = false
                                if standalone { onCloseStandalone?() }
                                router.openSettingsTab(.local, compact: compact)
                                platformOpenMainWindow()
                            } label: {
                                Label(hub.t("localDesktopOpenPrefs"), systemImage: "gearshape")
                            }
                        }

                        Section {
                            Button(role: .destructive) {
                                feedbackCount += 1
                                exitConfirmArmed = true
                            } label: {
                                Label(exitLabel, systemImage: standalone ? "xmark" : "arrow.down.right.and.arrow.up.left")
                                    .frame(maxWidth: .infinity, alignment: .center)
                            }
                            .accessibilityIdentifier(standalone ? "standalone.desktop.close" : "stage.desktop.exitFullscreen")
                        }
                    }
                    .hubForm()
                }
                .confirmationDialog(exitLabel, isPresented: $exitConfirmArmed, titleVisibility: .visible) {
                    Button(exitLabel, role: .destructive) {
                        isDrawerOpen = false
                        if standalone {
                            onCloseStandalone?()
                        } else if fullscreenMode == .display {
                            onToggleDisplayFullscreen?()
                        } else {
                            onTogglePageFullscreen?()
                        }
                    }
                    Button(hub.t("cancel"), role: .cancel) {}
                }
                .onChange(of: isDrawerOpen) { _, open in
                    if !open {
                        exitArmResetTask?.cancel()
                        exitConfirmArmed = false
                    }
                }
            }
        )
    }

    private var unifiedDisplayMenuContent: some View { DesktopUnifiedDisplayMenuContent(physicalDisplays: effectivePhysicalDisplays, activeDisplayId: controlClient.activeDisplayId, activeVirtualScreens: activeVirtualScreens, isVirtualTarget: isVirtualTarget, activeTarget: target, activeVirtualSlot: activeVirtualSlot, physicalSectionTitle: hub.t("deskPhysicalDisplaysSection"), virtualSectionTitle: hub.t("deskVirtualScreensSection"), formatVirtualLabel: { formattedVirtualScreenLabel($0) }, onSelectPhysical: { feedbackCount += 1; selectPhysicalDisplay($0) }, onSelectVirtual: { feedbackCount += 1; selectVirtualScreen($0) }) }
    private var targetSwitcherMenuContent: some View { DesktopTargetSwitcherMenuContent(physicalTargets: physicalTargets, basePhysicalTarget: basePhysicalTarget, effectiveSelfControl: effectiveSelfControl, standalone: standalone, selfControlTag: hub.t("deskSelfControlTag"), allScreensLabel: hub.t("stageAllScreens"), resolveDisplayName: { hub.desktopTargetDisplayName($0) }, isSelfControlTarget: { hub.isSelfControlDesktopTarget($0) }, onSelectTarget: { pendingPhysicalDisplayId = ""; switchDesktopTarget($0) }, onOpenAllScreens: onOpenAllScreens) }

    @ViewBuilder private func desktopFloatingBar(boxSize: CGSize) -> some View {
        let isCompactBar = boxSize.width < 540
        let isFullscreen = isFullscreenStage
        HStack(spacing: isCompactBar ? 4 : 6) {
            if viewport.isZoomed && !isFullscreen {
                Button {
                    feedbackCount += 1
                    platformTriggerDesktopHaptic(.selection)
                    viewport.reset()
                } label: {
                    Text(viewport.zoomPercentText)
                        .font(AppFont.font(.caption, weight: .semibold))
                        .monospacedDigit()
                        .foregroundStyle(p.stage)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 6)
                        .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(p.stageText))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(hub.t("deskResetZoom"))
                .help(hub.t("deskResetZoom"))
            }
            if !isCompactBar {
                stagePillButton(systemImage: streaming ? "pause.fill" : "play.fill", label: streaming ? hub.t("pause") : hub.t("resume"), active: false) {
                    feedbackCount += 1
                    streaming.toggle()
                }
            }
            if isCompactBar {
                if !inputReadOnly && platformIsTouch {
                    stagePillButton(systemImage: pointerMode == .trackpad ? "rectangle.and.hand.point.up.left.filled" : "hand.tap", label: pointerMode == .trackpad ? hub.t("deskInputTrackpad") : hub.t("deskInputDirectTouch"), active: pointerMode == .trackpad) {
                        feedbackCount += 1
                        platformTriggerDesktopHaptic(.selection)
                        let next = pointerMode.toggled; pointerMode = next
                        next.persist()
                    }
                    stagePillButton(systemImage: shouldShowSoftKeyboardAccessoryBar ? "keyboard.chevron.compact.down" : "keyboard", label: hub.t("aaInput"), active: shouldShowSoftKeyboardAccessoryBar) {
                        feedbackCount += 1
                        platformTriggerDesktopHaptic(.selection)
                        if shouldShowSoftKeyboardAccessoryBar || showText || draftFocused {
                            dismissSoftKeyboardState(dismissSystemKeyboard: true)
                        } else {
                            showText = true
                            draftFocused = true
                        }
                    }
                }
                stagePillButton(systemImage: audioEnabled ? "speaker.wave.2.fill" : "speaker.slash", label: audioEnabled ? hub.t("deskAudioMute") : hub.t("deskAudioUnmute"), active: audioEnabled) {
                    feedbackCount += 1
                    platformTriggerDesktopHaptic(.selection)
                    audioEnabled.toggle()
                }
                Menu {
                    Button {
                        feedbackCount += 1
                        streaming.toggle()
                    } label: {
                        Label(streaming ? hub.t("pause") : hub.t("resume"), systemImage: streaming ? "pause.fill" : "play.fill")
                    }
                    if hasMultipleScreens {
                        unifiedDisplayMenuContent
                    }
                    if !isFullscreen && (physicalTargets.count > 1 || (standalone && onOpenAllScreens != nil)) {
                        Section(hub.t("botDesktopTarget")) {
                            targetSwitcherMenuContent
                        }
                    }
                    Divider()
                    advancedDesktopMenuContent(boxSize: boxSize)
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                        .foregroundStyle(p.stageMute)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .hubBorderlessMenu()
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("moreActions"))
                .help(hub.t("moreActions"))
                if !isFullscreen {
                    stagePillButton(systemImage: "arrow.up.left.and.arrow.down.right", label: hub.t("fullscreen"), active: false) {
                        feedbackCount += 1
                        platformTriggerDesktopHaptic(.selection)
                        onTogglePageFullscreen?()
                    }
                }
            } else {
                stagePillButton(systemImage: audioEnabled ? "speaker.wave.2.fill" : "speaker.slash", label: audioEnabled ? hub.t("deskAudioMute") : hub.t("deskAudioUnmute"), active: audioEnabled) {
                    feedbackCount += 1
                    platformTriggerDesktopHaptic(.selection)
                    audioEnabled.toggle()
                }
                if hasMultipleScreens {
                    Menu {
                        unifiedDisplayMenuContent
                    } label: {
                        Image(systemName: "display.2")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .dynamicTypeSize(...DynamicTypeSize.xLarge)
                            .foregroundStyle(p.stageMute)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .hubBorderlessMenu()
                    .menuIndicator(.hidden)
                    .accessibilityLabel(hub.t("deskSwitchDisplay"))
                    .help(hub.t("deskSwitchDisplay"))
                }
                if !effectiveSelfControl {
                    stagePillButton(systemImage: viewOnly ? "eye.fill" : "eye", label: hub.t("deskViewOnly"), active: viewOnly) {
                        feedbackCount += 1
                        platformTriggerDesktopHaptic(.selection)
                        viewOnly.toggle()
                    }
                }
                if !inputReadOnly {
                    if platformIsTouch {
                        stagePillButton(systemImage: pointerMode == .trackpad ? "rectangle.and.hand.point.up.left.filled" : "hand.tap", label: pointerMode == .trackpad ? hub.t("deskInputTrackpad") : hub.t("deskInputDirectTouch"), active: pointerMode == .trackpad) {
                            feedbackCount += 1
                            platformTriggerDesktopHaptic(.selection)
                            let next = pointerMode.toggled; pointerMode = next
                            next.persist()
                        }
                        stagePillButton(systemImage: shouldShowSoftKeyboardAccessoryBar ? "keyboard.chevron.compact.down" : "keyboard", label: hub.t("aaInput"), active: shouldShowSoftKeyboardAccessoryBar) {
                            feedbackCount += 1
                            platformTriggerDesktopHaptic(.selection)
                            if shouldShowSoftKeyboardAccessoryBar || showText || draftFocused {
                                dismissSoftKeyboardState(dismissSystemKeyboard: true)
                            } else {
                                showText = true
                                draftFocused = true
                            }
                        }
                    } else if platformSupportsCaptureShortcuts {
                        stagePillButton(systemImage: captureSystemShortcuts ? "command.square.fill" : "command.square", label: hub.t("deskCaptureSystemShortcuts"), active: captureSystemShortcuts) {
                            feedbackCount += 1
                            captureSystemShortcuts.toggle()
                        }
                    }
                }
                if platformIsTouch {
                    Menu {
                        advancedDesktopMenuContent(boxSize: boxSize)
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .dynamicTypeSize(...DynamicTypeSize.xLarge)
                            .foregroundStyle(p.stageMute)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .hubBorderlessMenu()
                    .menuIndicator(.hidden)
                    .accessibilityLabel(hub.t("moreActions"))
                    .help(hub.t("moreActions"))
                } else {
                    Menu {
                        if !inputReadOnly {
                            Toggle(isOn: Binding(
                                get: { showText },
                                set: { v in
                                    showText = v
                                    draftFocused = v
                                }
                            )) { Label(hub.t("aaInput"), systemImage: "keyboard") }
                            if platformSupportsCaptureShortcuts {
                                Toggle(isOn: $captureShortcuts) { Label(hub.t("deskCaptureShortcuts"), systemImage: "command") }
                                Toggle(isOn: $captureSystemShortcuts) { Label(hub.t("deskCaptureSystemShortcuts"), systemImage: "command.square") }
                            }
                            if desktopSupportsRelativeMouse {
                                Toggle(isOn: $relativeMouseMode) { Label(hub.t("deskRelativeMouse"), systemImage: "cursorarrow.motionlines") }
                            }
                            Divider()
                        }
                        advancedDesktopMenuContent(boxSize: boxSize)
                        if !inputReadOnly {
                            Divider()
                            Button { send(isRemoteMac ? ["kind": "key", "key": "Tab", "code": "Tab", "meta": true] : ["kind": "key", "key": "Tab", "code": "Tab", "alt": true]) } label: { Label(hub.t("deskSwitchWindow"), systemImage: "macwindow.on.rectangle") }
                            Button { send(DesktopGestureEventBuilder.spaceLeft()) } label: { Label(hub.t("deskSpaceLeft"), systemImage: DesktopRemoteSystemAction.spaceLeft.systemImage) }
                            Button { send(DesktopGestureEventBuilder.spaceRight()) } label: { Label(hub.t("deskSpaceRight"), systemImage: DesktopRemoteSystemAction.spaceRight.systemImage) }
                            Button { send(DesktopGestureEventBuilder.missionControl()) } label: { Label(hub.t("deskMissionControl"), systemImage: DesktopRemoteSystemAction.missionControl.systemImage) }
                            Button { send(isRemoteMac ? ["kind": "key", "key": " ", "code": "Space", "meta": true] : ["kind": "key", "key": "Meta", "code": "MetaLeft"]) } label: { Label(hub.t("deskRemoteLauncher"), systemImage: "magnifyingglass") }
                            Button { send(["kind": "key", "key": "Delete", "code": "Delete", "ctrl": true, "alt": true]) } label: { Label("Ctrl+Alt+Del", systemImage: "exclamationmark.triangle") }
                            Button { send(isRemoteMac ? ["kind": "key", "key": "q", "code": "KeyQ", "ctrl": true, "meta": true] : ["kind": "key", "key": "l", "code": "KeyL", "meta": true]) } label: { Label(hub.t("deskLockScreen"), systemImage: "lock") }
                            Divider()
                            Button { send(isRemoteMac ? ["kind": "key", "key": "c", "code": "KeyC", "meta": true] : ["kind": "key", "key": "c", "code": "KeyC", "ctrl": true]) } label: { Label(hub.t("copy"), systemImage: "doc.on.doc") }
                            Button { send(isRemoteMac ? ["kind": "key", "key": "v", "code": "KeyV", "meta": true] : ["kind": "key", "key": "v", "code": "KeyV", "ctrl": true]) } label: { Label(hub.t("pasteClipboard"), systemImage: "doc.on.clipboard") }
                            Button { typeLocalClipboard() } label: { Label(hub.t("deskTypeClipboard"), systemImage: "keyboard.badge.ellipsis") }
                            Button {
                                _ = controlClient.sendClipboardGet()
                                showLocalHint(hub.t("deskClipboardSynced"))
                            } label: { Label(hub.t("deskClipboardPull"), systemImage: "arrow.down.doc") }
                            Button {
                                syncLocalClipboardToRemoteIfChanged(force: true)
                                showLocalHint(hub.t("deskClipboardSynced"))
                            } label: { Label(hub.t("deskClipboardPush"), systemImage: "arrow.up.doc") }
                            Divider()
                            Button(hub.t("keyEnter")) { send(["kind": "key", "key": "Return", "code": "Enter"]) }
                            Button(hub.t("keyBackspace")) { send(["kind": "key", "key": "Backspace", "code": "Backspace"]) }
                            Button("Delete") { send(["kind": "key", "key": "Delete", "code": "Delete"]) }
                            Button("Esc") { send(["kind": "key", "key": "Escape", "code": "Escape"]) }
                            Button("Tab") { send(["kind": "key", "key": "Tab", "code": "Tab"]) }
                            Divider()
                            Button(hub.t("keyScrollUp")) { send(["kind": "wheel", "dx": 0, "dy": -48]) }
                            Button(hub.t("keyScrollDown")) { send(["kind": "wheel", "dx": 0, "dy": 48]) }
                        }
                    } label: { Image(systemName: inputReadOnly ? "ellipsis.circle" : "keyboard").font(AppFont.font(.secondary, weight: .semibold)).dynamicTypeSize(...DynamicTypeSize.xLarge).foregroundStyle(showText && !inputReadOnly ? p.stage : p.stageMute).padding(.horizontal, 8).padding(.vertical, 6).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(showText && !inputReadOnly ? p.stageText : Color.clear)).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).hubBorderlessMenu().menuIndicator(.hidden).accessibilityLabel(inputReadOnly ? hub.t("moreActions") : hub.t("aaInput")).help(inputReadOnly ? hub.t("moreActions") : hub.t("aaInput"))
                }
                if !isFullscreen && (physicalTargets.count > 1 || (standalone && onOpenAllScreens != nil)) {
                    Menu {
                        targetSwitcherMenuContent
                    } label: { Image(systemName: "display").font(AppFont.font(.secondary, weight: .semibold)).dynamicTypeSize(...DynamicTypeSize.xLarge).foregroundStyle(p.stageMute).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).hubBorderlessMenu().menuIndicator(.hidden).accessibilityLabel(hub.t("botDesktopTarget")).help(hub.t("botDesktopTarget")).accessibilityIdentifier(standalone ? "standalone.desktop.targets" : "stage.desktop.targets")
                }
                if !isFullscreen {
                    if platformSupportsDisplayFullscreen {
                        stagePillButton(systemImage: "arrow.up.left.and.arrow.down.right.square", label: hub.t("deskPageFullscreen"), active: false) {
                            feedbackCount += 1
                            onTogglePageFullscreen?()
                        }
                        stagePillButton(systemImage: "arrow.up.left.and.arrow.down.right", label: hub.t("deskDisplayFullscreen"), active: false) {
                            feedbackCount += 1
                            onToggleDisplayFullscreen?()
                        }
                    } else {
                        stagePillButton(systemImage: "arrow.up.left.and.arrow.down.right", label: hub.t("fullscreen"), active: false) {
                            feedbackCount += 1
                            platformTriggerDesktopHaptic(.selection)
                            onTogglePageFullscreen?()
                        }
                    }
                }
            }
        }.padding(4).hubStageFloatingBarBackground(fallbackFill: p.stagePill).glassRowContainer(spacing: isCompactBar ? 4 : 6).shadow(color: Color.black.opacity(0.35), radius: 12, x: 0, y: 4).environment(\.colorScheme, .dark).environment(\.palette, Palette.dark)
    }
    private func stagePillButton(systemImage: String, label: String, active: Bool, action: @escaping () -> Void) -> some View { Button(action: action) { Image(systemName: systemImage).font(AppFont.font(.secondary, weight: .semibold)).dynamicTypeSize(...DynamicTypeSize.xLarge).foregroundStyle(active ? p.stage : p.stageMute).padding(.horizontal, 8).padding(.vertical, 6).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(active ? p.stageText : Color.clear)).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).help(label).accessibilityLabel(label).help(label) }
    @ViewBuilder private var desktopAccessoryBarOnly: some View {
        DesktopTouchShortcutBar(
            remotePlatform: controlClient.platform,
            modifiers: $stickyMods,
            onSendKey: { key, code in sendKeyWithSticky(key: key, code: code) },
            onSendCombo: { key, code, ctrl, meta in sendKeyCombo(key: key, code: code, ctrl: ctrl, meta: meta) },
            onSendPayload: { payload in send(payload) },
            onPasteClipboard: { pasteLocalClipboard() },
            onTypeClipboard: { typeLocalClipboard() },
            onPullClipboard: {
                _ = controlClient.sendClipboardGet()
                showLocalHint(hub.t("deskClipboardSynced"))
            },
            onPushClipboard: {
                syncLocalClipboardToRemoteIfChanged(force: true)
                showLocalHint(hub.t("deskClipboardSynced"))
            }
        )
    }
    @ViewBuilder private var desktopTextBar: some View {
        HStack(spacing: 8) {
            Button {
                feedbackCount += 1
                dismissSoftKeyboardState(dismissSystemKeyboard: true)
            } label: {
                Image(systemName: "keyboard.chevron.compact.down")
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
            }
            .composerGlassButton()
            .accessibilityLabel(hub.t("close"))
            .help(hub.t("close"))

            desktopAccessoryBarOnly
                .frame(maxWidth: .infinity)
        }
    }
    private func currentImageSize() -> CGSize? { let activeMeta = coordinator.fsm.currentTier.isPolling ? coordinator.fallbackMeta : streamCtrl.meta; if let m = activeMeta, m.imageWidth > 0, m.imageHeight > 0 { return CGSize(width: m.imageWidth, height: m.imageHeight) }; if let dm = controlClient.displayMetrics, dm.isValid { let iw = dm.pixelWidth > 0 ? dm.pixelWidth : dm.logicalWidth; let ih = dm.pixelHeight > 0 ? dm.pixelHeight : dm.logicalHeight; if iw > 0 && ih > 0 { return CGSize(width: iw, height: ih) } }; return nil }
    private func mapNormalized(nx: Double, ny: Double) -> DesktopMappedPoint? { let cx = min(max(nx, 0), 1); let cy = min(max(ny, 0), 1); let activeMeta = coordinator.fsm.currentTier.isPolling ? coordinator.fallbackMeta : streamCtrl.meta; let logicalX: Double; let logicalY: Double; let logicalW: Double; let logicalH: Double; if let dm = controlClient.displayMetrics, dm.isValid { logicalX = dm.logicalX; logicalY = dm.logicalY; logicalW = dm.logicalWidth; logicalH = dm.logicalHeight } else if let m = activeMeta, m.logicalWidth > 0, m.logicalHeight > 0 { logicalX = m.logicalX; logicalY = m.logicalY; logicalW = m.logicalWidth; logicalH = m.logicalHeight } else { return nil }; return DesktopMappedPoint(x: logicalX + cx * logicalW, y: logicalY + cy * logicalH, nx: cx, ny: cy) }; private func showTapRipple(at point: CGPoint, isRightClick: Bool) { rippleClearTask?.cancel(); let next = DesktopTapRipple(point: point, isRightClick: isRightClick); tapRipple = next; rippleClearTask = Task { try? await Task.sleep(nanoseconds: 320_000_000); guard !Task.isCancelled, tapRipple?.id == next.id else { return }; tapRipple = nil } }
    private func showLocalHint(_ text: String) { localHintTask?.cancel(); localHintText = text; localHintTask = Task { try? await Task.sleep(nanoseconds: 1_800_000_000); guard !Task.isCancelled else { return }; localHintText = "" } }; private func sendKeyWithSticky(key: String, code: String) { var ev: [String: Any] = ["kind": "key", "key": key, "code": code]; ev = stickyMods.applied(to: ev); if stickyMods.hasAny { stickyMods.reset() }; send(ev) }; private func sendKeyCombo(key: String, code: String, ctrl: Bool, meta: Bool) { var ev: [String: Any] = ["kind": "key", "key": key, "code": code]; if ctrl { ev["ctrl"] = true }; if meta { ev["meta"] = true }; if stickyMods.shift { ev["shift"] = true }; if stickyMods.alt { ev["alt"] = true }; if stickyMods.hasAny { stickyMods.reset() }; send(ev) }; private var isRemoteMac: Bool { controlClient.platform.lowercased().contains("darwin") }
    private func syncLocalClipboardToRemoteIfChanged(force: Bool) {
        guard isActive, !inputReadOnly, controlClient.connected else { return }
        if !force && !autoSyncClipboard { return }
        let cc = readClipboardChangeCount()
        if !force && cc == lastLocalPasteboardChangeCount { return }
        lastLocalPasteboardChangeCount = cc
        let clip = readClipboardString()
        if !clip.isEmpty {
            if !force && clip == lastSyncedClipboardText { return }
            lastSyncedClipboardText = clip
            _ = controlClient.sendClipboardSet(clip)
            return
        }
        let ctrl = controlClient
        let expectedForce = force
        let prevHash = lastSyncedClipboardImageHash
        Task {
            guard let encoded = await desktopReadClipboardPNGBase64Async() else { return }
            guard isActive, !inputReadOnly, ctrl.connected else { return }
            if !expectedForce && encoded.hash == prevHash { return }
            lastSyncedClipboardImageHash = encoded.hash
            _ = ctrl.sendClipboardSetImage(pngBase64: encoded.base64)
        }
    }
    private func scheduleRemoteClipboardPull() { guard isActive, controlClient.connected else { return }; clipboardPullTask?.cancel(); clipboardPullTask = Task { try? await Task.sleep(nanoseconds: 180_000_000); guard !Task.isCancelled, isActive, controlClient.connected else { return }; _ = controlClient.sendClipboardGet() } }
    private func shortcutAction(for body: [String: Any]) -> String? { guard let kind = (body["kind"] as? String)?.lowercased(), kind == "key" || kind == "keydown" else { return nil }; let meta = (body["meta"] as? Bool) ?? false; let ctrl = (body["ctrl"] as? Bool) ?? false; let alt = (body["alt"] as? Bool) ?? false; let shift = (body["shift"] as? Bool) ?? false; guard !alt else { return nil }; let isPrimaryMod = isRemoteMac ? (meta && !ctrl) : (ctrl && !meta); guard isPrimaryMod else { return nil }; let key = ((body["key"] as? String) ?? "").lowercased(); let code = (body["code"] as? String) ?? ""; if (key == "v" || code == "KeyV") && !shift { return "paste" }; if (key == "c" || code == "KeyC") && !shift { return "copy" }; if (key == "x" || code == "KeyX") && !shift { return "cut" }; return nil }; private func pasteLocalClipboard() { let clip = readClipboardString(); guard !clip.isEmpty else { showLocalHint(hub.t("clipboardEmpty")); return }; lastSyncedClipboardText = clip; lastLocalPasteboardChangeCount = readClipboardChangeCount(); _ = controlClient.sendClipboardSet(clip); send(["kind": "text", "text": clip]) }
    private func typeLocalClipboard() {
        guard !inputReadOnly else { return }
        let clip = readClipboardString()
        guard !clip.isEmpty else { showLocalHint(hub.t("clipboardEmpty")); return }
        if controlClient.sendTypeText(clip) {
            showLocalHint(hub.t("deskTypeClipboardSent"))
        } else {
            send(["kind": "text", "text": clip])
            showLocalHint(hub.t("deskTypeClipboardSent"))
        }
    }
    private func releaseAllStuckKeys() {
        stickyMods.reset()
        _ = controlClient.sendReleaseAll()
        controlClient.sendBlur()
        showLocalHint(hub.t("deskReleaseAllSent"))
    }
    private func refreshVideoStream() {
        _ = controlClient.sendRefreshStream()
        streamCtrl.refreshDecoder()
        if !streamCtrl.isAlive || coordinator.fsm.state != .streaming {
            coordinator.manualRetry()
        }
        showLocalHint(hub.t("deskRefreshStreamSent"))
    }
    private func map(_ loc: CGPoint, in box: CGSize, clamp: Bool = false) -> DesktopMappedPoint? {
        guard box.width > 0, box.height > 0 else { return nil }; let imageW: Double; let imageH: Double; let logicalX: Double; let logicalY: Double; let logicalW: Double; let logicalH: Double; let activeMeta = coordinator.fsm.currentTier.isPolling ? coordinator.fallbackMeta : streamCtrl.meta; if let m = activeMeta, m.imageWidth > 0, m.imageHeight > 0 { imageW = m.imageWidth; imageH = m.imageHeight; if let dm = controlClient.displayMetrics, dm.isValid { logicalX = dm.logicalX; logicalY = dm.logicalY; logicalW = dm.logicalWidth; logicalH = dm.logicalHeight } else { logicalX = m.logicalX; logicalY = m.logicalY; logicalW = m.logicalWidth; logicalH = m.logicalHeight } } else if let dm = controlClient.displayMetrics, dm.isValid { imageW = dm.pixelWidth > 0 ? dm.pixelWidth : dm.logicalWidth; imageH = dm.pixelHeight > 0 ? dm.pixelHeight : dm.logicalHeight; logicalX = dm.logicalX; logicalY = dm.logicalY; logicalW = dm.logicalWidth; logicalH = dm.logicalHeight } else { return nil }; let scale = min(box.width / imageW, box.height / imageH); let dw = imageW * scale; let dh = imageH * scale; var rx = (loc.x - (box.width - dw) / 2) / dw; var ry = (loc.y - (box.height - dh) / 2) / dh; if !(0...1).contains(rx) || !(0...1).contains(ry) { guard clamp else { return nil }; rx = min(max(rx, 0), 1); ry = min(max(ry, 0), 1) }; return DesktopMappedPoint(x: logicalX + rx * logicalW, y: logicalY + ry * logicalH, nx: rx, ny: ry)
    }
    func send(_ body: [String: Any]) {
        guard isActive, !inputReadOnly else { return }
        let alreadyCoalesced = (body[DesktopControlClient.coalescedMarkerKey] as? Bool) == true
        let rawKind = (body["kind"] as? String) ?? ""
        if rawKind == "move" || rawKind == "wheel" {
            let fastPayload: [String: Any]
            if alreadyCoalesced {
                var stripped = body
                stripped.removeValue(forKey: DesktopControlClient.coalescedMarkerKey)
                fastPayload = stripped
            } else {
                fastPayload = body
            }
            if controlClient.sendInput(fastPayload, alreadyCoalesced: alreadyCoalesced) { return }
            if streamCtrl.connected && !streamCtrl.isV2Mode {
                streamCtrl.sendInput(fastPayload)
            }
            return
        }
        var cleanBody = body
        cleanBody.removeValue(forKey: DesktopControlClient.coalescedMarkerKey)
        let payload = DesktopShortcutMapper.translate(cleanBody, clientIsMac: !platformIsTouch, remotePlatform: controlClient.platform, mode: effectiveKeyRemapMode)
        let clipAction = shortcutAction(for: payload)
        if clipAction == "paste" { syncLocalClipboardToRemoteIfChanged(force: true) }
        if controlClient.sendInput(payload, alreadyCoalesced: alreadyCoalesced) {
            if clipAction == "copy" || clipAction == "cut" { scheduleRemoteClipboardPull() }
            return
        }
        if streamCtrl.connected && !streamCtrl.isV2Mode {
            streamCtrl.sendInput(payload)
            return
        }
        let kind = (payload["kind"] as? String) ?? ""
        guard kind != "move", coordinator.fsm.state == .degradedPolling, coordinator.fallbackImage != nil else { return }
        var b = payload; b["target"] = target
        Task {
            do {
                try await hub.sendDesktopInput(b)
            } catch {
                if let hubErr = error as? HubError, !hubErr.code.isEmpty {
                    controlClient.recordInputError(code: hubErr.code, message: hubErr.message, ownerName: hubErr.ownerClientName ?? "")
                }
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }
    private func sendText() { guard !draft.isEmpty else { return }; let txt = draft; draft = ""; send(["kind": "text", "text": txt]) }
    private func sendDirectText(_ text: String) {
        guard !text.isEmpty, !inputReadOnly else { return }
        if stickyMods.hasAny {
            if let hit = DesktopStickyModifiers.shortcutKeyFromTypedDelta(oldText: "", newText: text) {
                sendKeyWithSticky(key: hit.key, code: hit.code)
                return
            }
            stickyMods.reset()
        }
        var chunk = ""
        let flush = {
            if !chunk.isEmpty {
                send(["kind": "text", "text": chunk])
                chunk = ""
            }
        }
        for ch in text {
            if ch == "\n" || ch == "\r" {
                flush()
                sendKeyWithSticky(key: "Return", code: "Enter")
            } else if ch == "\t" {
                flush()
                sendKeyWithSticky(key: "Tab", code: "Tab")
            } else {
                chunk.append(ch)
            }
        }
        flush()
    }
    private func pollV1State() async { while !Task.isCancelled && streaming && windowVisible && isActive && !hub.supports("desktop.v2") { if let st = try? await hub.fetchDesktopState(target) { if st.status?.screenRecording == "denied" { coordinator.notifyPermissionDenied(message: hub.t("deskScreenRecordingDenied")); break } }; let ready = (coordinator.fsm.state == .streaming) || (coordinator.fsm.state == .degradedPolling && coordinator.fallbackImage != nil); let interval: UInt64 = ready ? 10_000_000_000 : 2_000_000_000; try? await Task.sleep(nanoseconds: interval) } }

    @ViewBuilder private func advancedDesktopMenuContent(boxSize: CGSize) -> some View {
        if !effectiveSelfControl {
            Toggle(isOn: $viewOnly) {
                Label(hub.t("deskViewOnly"), systemImage: "eye")
            }
        }
        Toggle(isOn: $showStatsHUD) {
            Label(hub.t("deskStatsHud"), systemImage: "gauge.with.dots.needle.67percent")
        }
        Picker(hub.t("deskQualityPreset"), selection: $qualityPresetRaw) {
            ForEach(DesktopQualityPreset.allCases) { preset in
                Text(hub.t(preset.i18nKey)).tag(preset.rawValue)
            }
        }
        Picker(hub.t("deskInfoFps"), selection: $targetFps) {
            Text(hub.t("deskPresetAuto")).tag(0)
            Text("15 fps").tag(15)
            Text("30 fps").tag(30)
            Text("60 fps").tag(60)
            Text("120 fps").tag(120)
        }
        Button {
            refreshVideoStream()
        } label: { Label(hub.t("deskRefreshStream"), systemImage: "arrow.clockwise") }
        Divider()
        Button { viewport.reset() } label: { Label(hub.t("deskZoomFit"), systemImage: "arrow.up.left.and.arrow.down.right") }
        Button {
            let imgSize = currentImageSize()
            let targetScale = DesktopViewportState.actualSizeScale(boxSize: boxSize, imageSize: imgSize)
            viewport = viewport.settingScale(targetScale, boxSize: boxSize, imageSize: imgSize)
        } label: { Label(hub.t("deskZoomActual"), systemImage: "1.magnifyingglass") }
        Button {
            viewport = viewport.settingScale(viewport.scale * 1.25, boxSize: boxSize, imageSize: currentImageSize())
        } label: { Label(hub.t("deskZoomIn"), systemImage: "plus.magnifyingglass") }
        Button {
            viewport = viewport.settingScale(viewport.scale / 1.25, boxSize: boxSize, imageSize: currentImageSize())
        } label: { Label(hub.t("deskZoomOut"), systemImage: "minus.magnifyingglass") }
        Button {
            captureAndSaveScreenshot()
        } label: { Label(hub.t("deskTakeScreenshot"), systemImage: "camera") }
        .disabled(capturingScreenshot)
        if !inputReadOnly {
            Divider()
            Toggle(isOn: Binding(
                get: { swapCmdCtrl },
                set: { next in
                    swapCmdCtrlUserOverridden = true
                    swapCmdCtrl = next
                }
            )) {
                Label(hub.t("deskSwapCmdCtrl"), systemImage: "arrow.left.arrow.right")
            }
            Toggle(isOn: $autoSyncClipboard) {
                Label(hub.t("deskAutoClipboard"), systemImage: "clipboard")
            }
            Picker(hub.t("deskGestureMode"), selection: $gestureModeRaw) {
                Text(hub.t("deskGestureLocalZoom")).tag(DesktopGestureMode.localZoom.rawValue)
                Text(hub.t("deskGestureRemote")).tag(DesktopGestureMode.remoteGestures.rawValue)
            }
            Picker(hub.t("deskKeyRemap"), selection: $keyRemapModeRaw) {
                Text(hub.t("deskKeyRemapAuto")).tag(DesktopKeyRemapMode.auto.rawValue)
                Text(hub.t("deskKeyRemapSwap")).tag(DesktopKeyRemapMode.swapCmdCtrl.rawValue)
                Text(hub.t("deskKeyRemapRaw")).tag(DesktopKeyRemapMode.raw.rawValue)
            }
            Divider()
            Button {
                typeLocalClipboard()
            } label: { Label(hub.t("deskTypeClipboard"), systemImage: "keyboard.badge.ellipsis") }
            Button {
                releaseAllStuckKeys()
            } label: { Label(hub.t("deskReleaseAll"), systemImage: "escape") }
            Button {
                let w = max(320, Int(boxSize.width.rounded()))
                let h = max(240, Int(boxSize.height.rounded()))
                let scale = desktopDisplayScaleFactor()
                if controlClient.sendResizeDisplay(width: w, height: h, scale: scale) {
                    showLocalHint(hub.t("deskMatchWindowSizeSent"))
                }
            } label: { Label(hub.t("deskMatchWindowSize"), systemImage: "aspectratio") }
            Button {
                showFileTransferSheet = true
                Task { await loadRemoteFiles() }
            } label: { Label(hub.t("deskFileTransfer"), systemImage: "folder.badge.plus") }
            Divider()
            Toggle(isOn: Binding(
                get: { controlClient.curtainEnabled },
                set: { next in _ = controlClient.sendCurtain(enabled: next) }
            )) { Label(hub.t("deskPrivacyCurtain"), systemImage: "eye.slash") }
            Toggle(isOn: Binding(
                get: { controlClient.lockOnDisconnect },
                set: { next in _ = controlClient.sendSessionOptions(lockOnDisconnect: next) }
            )) { Label(hub.t("deskLockOnDisconnect"), systemImage: "lock.shield") }
            Button {
                if controlClient.sendWakeUnlock() {
                    showLocalHint(hub.t("deskWakeUnlockSent"))
                } else {
                    showLocalHint(hub.t("deskWakeUnlockSent"))
                    Task { await coordinator.wakeAndRetry() }
                }
            } label: { Label(hub.t("deskWakeUnlock"), systemImage: "lock.open") }
        }
        Divider()
        Button {
            isDrawerOpen = false
            if standalone { onCloseStandalone?() }
            router.openSettingsTab(.local, compact: compact)
            platformOpenMainWindow()
        } label: { Label(hub.t("localDesktopOpenPrefs"), systemImage: "gearshape") }
    }

    @ViewBuilder private var fileTransferSheetView: some View {
        HubSheetScaffold(
            title: hub.t("deskFileTransfer"),
            onClose: { showFileTransferSheet = false },
            actionTitle: hub.t("deskFileUpload"),
            actionDisabled: fileUploading || inputReadOnly,
            loading: fileUploading,
            onAction: { showFileImporter = true }
        ) {
            Form {
                if !fileTransferError.isEmpty {
                    Section {
                        Text(fileTransferError)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.danger)
                    }
                }
                Section {
                    if filesLoading {
                        HStack(spacing: 8) {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                            Text(hub.t("loading"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    } else if remoteFiles.isEmpty {
                        Text(hub.t("deskNoTransferFiles"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    } else {
                        ForEach(remoteFiles) { file in
                            HStack(spacing: 10) {
                                Image(systemName: file.isDir == true ? "folder" : "doc")
                                    .font(AppFont.font(.body))
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(file.name)
                                        .font(AppFont.font(.body))
                                        .foregroundStyle(p.text)
                                        .lineLimit(1)
                                    if let sz = file.size, sz >= 0 {
                                        Text(fastFormatByteCount(sz))
                                            .font(AppFont.font(.caption))
                                            .foregroundStyle(p.mute)
                                    }
                                }
                                Spacer(minLength: 8)
                                if file.isDir != true {
                                    Button {
                                        downloadRemoteFile(file.name)
                                    } label: {
                                        HubLoadingLabel(loading: downloadingFileName == file.name) {
                                            Label(hub.t("deskFileDownload"), systemImage: "arrow.down.circle")
                                        }
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(platformControlSize)
                                    .disabled(downloadingFileName != nil)
                                }
                            }
                        }
                    }
                } header: {
                    HStack {
                        Text(hub.t("deskRemoteFiles"))
                            .font(AppFont.sectionHeader)
                        Spacer()
                        Button {
                            Task { await loadRemoteFiles() }
                        } label: {
                            Label(hub.t("refreshFiles"), systemImage: "arrow.clockwise")
                                .labelStyle(.iconOnly)
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(hub.t("refreshFiles"))
                        .help(hub.t("refreshFiles"))
                    }
                }
            }
            .hubForm()
        }
    }

    private func loadRemoteFiles() async {
        filesLoading = true
        fileTransferError = ""
        defer { filesLoading = false }
        do {
            remoteFiles = try await DesktopFileTransferClient.listFiles(
                baseURL: hub.baseURL,
                authToken: hub.authToken,
                target: target
            )
        } catch {
            fileTransferError = errText(error, hub.t("opFailed"))
        }
    }

    private func handleDroppedFileProviders(_ providers: [NSItemProvider]) {
        for provider in providers where provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
            provider.loadItem(forTypeIdentifier: UTType.fileURL.identifier, options: nil) { item, _ in
                let resolvedURL: URL?
                if let url = item as? URL {
                    resolvedURL = url
                } else if let data = item as? Data, let url = URL(dataRepresentation: data, relativeTo: nil) {
                    resolvedURL = url
                } else {
                    resolvedURL = nil
                }
                guard let url = resolvedURL else { return }
                Task { @MainActor in
                    uploadFileURLs([url])
                }
            }
        }
    }

    private func uploadFileURLs(_ urls: [URL]) {
        guard !urls.isEmpty, !inputReadOnly else { return }
        fileUploading = true
        fileTransferError = ""
        let currentTarget = target
        let base = hub.baseURL
        let token = hub.authToken
        Task {
            defer { fileUploading = false }
            var uploadedCount = 0
            for url in urls {
                do {
                    try await DesktopFileTransferClient.uploadFile(
                        baseURL: base,
                        authToken: token,
                        target: currentTarget,
                        fileURL: url
                    )
                    uploadedCount += 1
                } catch {
                    fileTransferError = errText(error, hub.t("deskFileUploadFailed"))
                }
            }
            if uploadedCount > 0 {
                showLocalHint(hub.t("deskFileUploaded"))
                if showFileTransferSheet {
                    await loadRemoteFiles()
                }
            } else if !fileTransferError.isEmpty {
                showLocalHint(fileTransferError)
            }
        }
    }

    private func downloadRemoteFile(_ name: String) {
        guard downloadingFileName == nil else { return }
        downloadingFileName = name
        fileTransferError = ""
        let currentTarget = target
        let base = hub.baseURL
        let token = hub.authToken
        Task {
            defer { downloadingFileName = nil }
            do {
                let data = try await DesktopFileTransferClient.downloadFileData(
                    baseURL: base,
                    authToken: token,
                    target: currentTarget,
                    name: name
                )
                if let savedURL = desktopSaveDownloadedFile(data, filename: name) {
                    showLocalHint(hub.t("deskFileDownloaded"))
                    desktopPresentShareURL(savedURL)
                } else {
                    fileTransferError = hub.t("opFailed")
                }
            } catch {
                fileTransferError = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func captureAndSaveScreenshot() {
        guard !capturingScreenshot else { return }
        capturingScreenshot = true
        let existingImage = coordinator.fallbackImage ?? streamCtrl.stillImage
        let currentTarget = target
        let isViewOnly = effectiveSelfControl
        Task {
            defer { capturingScreenshot = false }
            var img = existingImage
            if img == nil {
                if let fr = try? await hub.fetchDesktopFrame(currentTarget, viewOnly: isViewOnly),
                   !fr.jpegBase64.isEmpty,
                   let data = Data(base64Encoded: fr.jpegBase64) {
                    img = await decodePlatformImage(from: data)
                }
            }
            guard let finalImg = img, let savedURL = desktopSaveScreenshotPNG(finalImg) else {
                showLocalHint(hub.t("opFailed"))
                return
            }
            showLocalHint(hub.t("deskScreenshotSaved"))
            desktopPresentShareURL(savedURL)
        }
    }
}

private struct DesktopDrawerRemoteSpacesSection: View {
    @Environment(HubStore.self) private var hub
    let onAction: (DesktopRemoteSystemAction) -> Void

    var body: some View {
        Section(hub.t("deskRemoteSpaces")) {
            Button {
                onAction(.spaceLeft)
            } label: {
                Label(hub.t("deskSpaceLeft"), systemImage: DesktopRemoteSystemAction.spaceLeft.systemImage)
            }
            Button {
                onAction(.missionControl)
            } label: {
                Label(hub.t("deskMissionControl"), systemImage: DesktopRemoteSystemAction.missionControl.systemImage)
            }
            Button {
                onAction(.spaceRight)
            } label: {
                Label(hub.t("deskSpaceRight"), systemImage: DesktopRemoteSystemAction.spaceRight.systemImage)
            }
        }
    }
}

private struct StageDesktopTopBannersView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let resolvedBotId: String?
    let activeTakeover: TakeoverRequest?
    let showAccessibilityBanner: Bool
    let fullscreenSafeInsets: EdgeInsets
    @Binding var target: String
    @Binding var accessibilityBannerDismissed: Bool
    @Binding var feedbackCount: Int

    @State private var resolvingTakeover = false
    @State private var takeoverExpanded = false
    @State private var expandedTakeoverId: String? = nil

    var body: some View {
        VStack(spacing: 0) {
            if hub.activeDesktopTarget.temporary {
                let tempLabel = Text(hub.t("tempDesktopBanner", ["name": hub.activeDesktopTarget.name ?? hub.activeDesktopTarget.target])).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.stageText)
                let switchBtn = Button(hub.t("switchBackLocal")) {
                    let defTarget = hub.defaultDesktopTargetId
                    feedbackCount += 1; target = defTarget
                    Task { try? await hub.setActiveDesktopTarget(defTarget) }
                }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .tint(p.stageText)
                HubAdaptiveBannerRow(spacing: 10) {
                    tempLabel.lineLimit(3)
                } actions: {
                    switchBtn
                }.padding(.horizontal, 12).padding(.vertical, 8).background(p.stagePill, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).environment(\.colorScheme, .dark).padding(.horizontal, 12).padding(.top, 8)
            }
            if let to = activeTakeover {
                let botLabel = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let matchedTask = to.taskId.flatMap { tid in (to.botId ?? resolvedBotId).flatMap { hub.task(for: tid, botId: $0) } }
                let deviceLabel = StageStateOps.resolveTakeoverDeviceName(takeover: to, task: matchedTask, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
                let titleParts = [hub.t("takeoverTitle"), deviceLabel.isEmpty ? nil : deviceLabel, botLabel.isEmpty ? nil : botLabel].compactMap { $0 }
                let title = titleParts.joined(separator: " · ")
                let reason = (to.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let isLongReason = StageStateOps.isLongTakeoverReason(reason)
                let isExpanded = takeoverExpanded && expandedTakeoverId == to.id
                let resumeBtn = Button {
                    guard !resolvingTakeover else { return }; resolvingTakeover = true; feedbackCount += 1
                    Task { defer { resolvingTakeover = false }; try? await hub.resolveTakeover(to.id) }
                } label: {
                    HubLoadingLabel(loading: resolvingTakeover) { Text(hub.t("doneResumeAI")) }
                }.buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(p.stageText).hubProminentForeground(disabled: resolvingTakeover, activeForeground: p.stage).disabled(resolvingTakeover)
                let headerAndReason = VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .center, spacing: 6) {
                        Image(systemName: "hand.raised.fill").font(AppFont.font(.secondary)).foregroundStyle(p.busy).accessibilityHidden(true)
                        Text(title).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.stageText).lineLimit(1).minimumScaleFactor(0.85).layoutPriority(1)
                        if isLongReason {
                            Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.stageMute).rotationEffect(.degrees(isExpanded ? 180 : 0)).accessibilityHidden(true)
                        }
                    }
                    if !reason.isEmpty {
                        Text(reason)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.stageText)
                            .lineLimit(isLongReason && !isExpanded ? 4 : nil)
                            .fixedSize(horizontal: false, vertical: true)
                            .multilineTextAlignment(.leading)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                HubAdaptiveBannerRow(spacing: 10) {
                    if isLongReason {
                        Button {
                            withAnimation(.easeOut(duration: 0.18)) {
                                if expandedTakeoverId == to.id { takeoverExpanded.toggle() } else { expandedTakeoverId = to.id; takeoverExpanded = true }
                            }
                        } label: {
                            headerAndReason.frame(minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(reason)
                    } else {
                        headerAndReason
                            .textSelection(.enabled)
                            .help(reason.isEmpty ? title : reason)
                    }
                } actions: {
                    resumeBtn
                }.padding(.horizontal, 12).padding(.vertical, 8).background(p.stagePill, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).environment(\.colorScheme, .dark).padding(.horizontal, 12).padding(.top, 8)
            }
            if showAccessibilityBanner {
                accessibilityBanner.padding(.horizontal, 12).padding(.top, 8)
            }
        }
        .padding(.top, fullscreenSafeInsets.top)
        .padding(.leading, fullscreenSafeInsets.leading)
        .padding(.trailing, fullscreenSafeInsets.trailing)
    }

    private var accessibilityBanner: some View {
        let icon = Image(systemName: "hand.raised.slash").font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.stageText).accessibilityHidden(true)
        let copy = VStack(alignment: .leading, spacing: 2) {
            Text(hub.t("deskAccessibilityDenied")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.stageText).lineLimit(2)
            if !platformSupportsAppRelaunch { Text(hub.t("deskRestartToApplyPerm")).font(AppFont.font(.caption)).foregroundStyle(p.stageMute).lineLimit(2) }
        }
        let openSettingsBtn = Button(hub.t("deskPermOpenSettings")) { feedbackCount += 1; platformOpenDesktopPrivacySettings(permission: "accessibility", hub: hub, target: target) }.buttonStyle(.borderedProminent)
            .controlSize(platformControlSize)
            .tint(p.stageText).hubProminentForeground(activeForeground: p.stage).lineLimit(1).minimumScaleFactor(0.85)
        let relaunchBtn = Button(hub.t("deskRestartToApplyPerm")) { feedbackCount += 1; platformRelaunchPebbleApp() }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .tint(p.stageText).lineLimit(1).minimumScaleFactor(0.85)
        let dismissBtn = Button { feedbackCount += 1; accessibilityBannerDismissed = true } label: { Image(systemName: "xmark").font(AppFont.font(.caption, weight: .semibold)) }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .tint(p.stageMute).accessibilityLabel(hub.t("close")).help(hub.t("close"))
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: 10) {
                icon; copy; Spacer(minLength: 4)
                HStack(spacing: 8) { openSettingsBtn; if platformSupportsAppRelaunch { relaunchBtn }; dismissBtn }.fixedSize(horizontal: true, vertical: false)
            }
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 10) { icon; copy; Spacer(minLength: 4); dismissBtn }
                FlowLayout(spacing: 8) { openSettingsBtn; if platformSupportsAppRelaunch { relaunchBtn } }
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(p.stagePill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .environment(\.colorScheme, .dark)
    }
}

private struct StageDesktopCoordinatorSyncModifier: ViewModifier {
    let coordinator: DesktopStageCoordinator
    @Binding var serverFlaggedSelfControl: Bool
    @Binding var streaming: Bool
    @Binding var fallbackImage: PlatformImage?
    let onSyncBoundState: () -> Void

    func body(content: Content) -> some View {
        content
            .onChange(of: coordinator.fsm.lastErrorCode) { _, nextCode in
                if nextCode == "self_control_blocked" { serverFlaggedSelfControl = true }
                onSyncBoundState()
            }
            .onChange(of: coordinator.fsm.state) { _, next in
                onSyncBoundState()
                if next == .blockedPermission && streaming { streaming = false }
            }
            .onChange(of: coordinator.fsm.currentTier) { _, _ in onSyncBoundState() }
            .onChange(of: coordinator.fallbackImage) { _, img in fallbackImage = img }
            .onChange(of: coordinator.fsm.lastErrorMessage) { _, _ in onSyncBoundState() }
    }
}

private struct StageDesktopControlSyncModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.hubDesktopBackgroundPaused) private var desktopBackgroundPaused

    let controlClient: DesktopControlClient
    let coordinator: DesktopStageCoordinator
    let target: String
    let isActive: Bool
    let desktopKeepalive: Bool
    let autoSyncClipboard: Bool
    let swapCmdCtrlUserOverridden: Bool
    let qualityPresetRaw: String
    let targetFps: Int
    @Binding var serverFlaggedSelfControl: Bool
    @Binding var accessibilityBannerDismissed: Bool
    @Binding var swapCmdCtrl: Bool
    @Binding var viewOnly: Bool
    @Binding var relativeMouseMode: Bool
    @Binding var captureSystemShortcuts: Bool
    @Binding var loupeState: DesktopPrecisionLoupeState?
    @Binding var streaming: Bool
    let onDismissSoftKeyboard: (Bool) -> Void
    let onSyncLocalClipboard: (Bool) -> Void

    func body(content: Content) -> some View {
        content
            .onChange(of: controlClient.selfControl) { _, sc in
                if sc && controlClient.isRunningForTarget == target { serverFlaggedSelfControl = true }
            }
            .onChange(of: controlClient.screenRecordingDenied) { _, denied in
                if denied { coordinator.notifyPermissionDenied(message: hub.t("deskScreenRecordingDenied")) }
            }
            .onChange(of: controlClient.targetStateSeq) { _, _ in
                if !controlClient.targetState.isEmpty { coordinator.notifyControlTargetState(state: controlClient.targetState, code: controlClient.targetStateCode, error: controlClient.targetStateError) }
            }
            .onChange(of: controlClient.accessibilityDenied) { _, denied in
                if denied { accessibilityBannerDismissed = false }
            }
            .onChange(of: controlClient.platform) { _, plat in
                guard !swapCmdCtrlUserOverridden else { return }
                swapCmdCtrl = DesktopShortcutMapper.shouldAutoSwapCmdCtrl(remotePlatform: plat)
            }
            .onChange(of: controlClient.serverViewOnly) { _, next in
                if viewOnly != next { viewOnly = next }
            }
            .onChange(of: viewOnly) { _, next in
                controlClient.viewOnly = next
                if next {
                    relativeMouseMode = false
                    captureSystemShortcuts = false
                    onDismissSoftKeyboard(true)
                    controlClient.sendBlur()
                }
            }
            .onChange(of: qualityPresetRaw) { _, next in
                guard isActive, desktopKeepalive else { return }
                coordinator.setQualityPreset(next)
            }
            .onChange(of: targetFps) { _, next in
                guard isActive, desktopKeepalive else { return }
                coordinator.setTargetFPS(next)
            }
            .onChange(of: streaming) { _, shouldStream in
                guard isActive, desktopKeepalive else { return }
                if !shouldStream {
                    if coordinator.fsm.state != .blockedPermission && coordinator.fsm.state != .paused { coordinator.pause() }
                } else {
                    if coordinator.fsm.state == .paused {
                        coordinator.resume()
                    } else if coordinator.fsm.state == .blockedPermission || coordinator.fsm.state == .error || coordinator.fsm.state == .disconnected {
                        coordinator.manualRetry()
                    }
                }
            }
            .onChange(of: scenePhase) { _, next in
                if next != .active {
                    onDismissSoftKeyboard(true)
                    if isActive {
                        relativeMouseMode = false
                        captureSystemShortcuts = false
                        loupeState = nil
                        controlClient.sendBlur()
                    }
                } else if next == .active, isActive, autoSyncClipboard {
                    onSyncLocalClipboard(false)
                }
            }
            .onChange(of: desktopBackgroundPaused) { _, paused in
                guard isActive else { return }
                controlClient.setSoftPaused(paused)
                coordinator.setBackgroundPaused(paused)
            }
            .task(id: "\(isActive)|\(streaming)|\(scenePhase == .active)|\(target)|\(coordinator.fsm.state.rawValue)|\(coordinator.fsm.lastErrorCode)") {
                guard isActive, streaming, scenePhase == .active,
                      coordinator.fsm.state == .error,
                      coordinator.fsm.lastErrorCode == "target_offline" else { return }
                while !Task.isCancelled {
                    try? await Task.sleep(nanoseconds: 3_500_000_000)
                    guard !Task.isCancelled, isActive, streaming,
                          coordinator.fsm.state == .error,
                          coordinator.fsm.lastErrorCode == "target_offline" else { break }
                    if (try? await hub.fetchDesktopState(target)) != nil {
                        _ = try? await hub.refreshDesktopTargets(force: true)
                        coordinator.manualRetry()
                        break
                    }
                }
            }
            .onChange(of: hub.clusterStatus) { _, _ in
                guard isActive, streaming, scenePhase == .active,
                      coordinator.fsm.state == .error,
                      coordinator.fsm.lastErrorCode == "target_offline" else { return }
                Task { @MainActor in
                    if (try? await hub.fetchDesktopState(target)) != nil {
                        coordinator.manualRetry()
                    }
                }
            }
    }
}

private struct DesktopUnifiedDisplayMenuContent: View {
    let physicalDisplays: [DesktopStageDisplayInfo]
    let activeDisplayId: String
    let activeVirtualScreens: [DesktopMachineVirtualScreen]
    let isVirtualTarget: Bool
    let activeTarget: String
    let activeVirtualSlot: String
    let physicalSectionTitle: String
    let virtualSectionTitle: String
    let formatVirtualLabel: (DesktopMachineVirtualScreen) -> String
    let onSelectPhysical: (String) -> Void
    let onSelectVirtual: (DesktopMachineVirtualScreen) -> Void

    var body: some View {
        if !physicalDisplays.isEmpty {
            Section(physicalSectionTitle) {
                ForEach(physicalDisplays) { disp in
                    let isSelected = !isVirtualTarget && (disp.id == activeDisplayId || (activeDisplayId.isEmpty && disp.isPrimary))
                    Button {
                        onSelectPhysical(disp.id)
                    } label: {
                        Label(disp.displayLabel, systemImage: isSelected ? "checkmark" : "display")
                    }
                }
            }
        }
        if !activeVirtualScreens.isEmpty {
            Section(virtualSectionTitle) {
                ForEach(activeVirtualScreens) { vs in
                    let isSelected = isVirtualTarget && (vs.id == activeTarget || (vs.slot ?? "") == activeVirtualSlot)
                    Button {
                        onSelectVirtual(vs)
                    } label: {
                        Label(formatVirtualLabel(vs), systemImage: isSelected ? "checkmark" : "rectangle.on.rectangle")
                    }
                }
            }
        }
    }
}

private struct DesktopTargetSwitcherMenuContent: View {
    let physicalTargets: [DesktopTarget]
    let basePhysicalTarget: String
    let effectiveSelfControl: Bool
    let standalone: Bool
    let selfControlTag: String
    let allScreensLabel: String
    let resolveDisplayName: (DesktopTarget) -> String
    let isSelfControlTarget: (String) -> Bool
    let onSelectTarget: (String) -> Void
    let onOpenAllScreens: (() -> Void)?

    var body: some View {
        if effectiveSelfControl { Section { Text(selfControlTag) } }
        ForEach(physicalTargets) { tr in
            let base = resolveDisplayName(tr)
            let lbl = isSelfControlTarget(tr.id) ? "\(base) (\(selfControlTag))" : base
            Button {
                onSelectTarget(tr.id)
            } label: {
                Label(lbl, systemImage: tr.id == basePhysicalTarget ? "checkmark" : "display")
            }
        }
        if standalone, let onOpenAllScreens {
            Divider()
            Button { onOpenAllScreens() } label: { Label(allScreensLabel, systemImage: "square.grid.2x2") }
        }
    }
}

private struct StageDesktopVirtualScreenSyncModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    let controlClient: DesktopControlClient
    let target: String
    let basePhysicalTarget: String
    let isVirtualTarget: Bool
    let isActive: Bool
    let windowVisible: Bool
    @Binding var physicalDisplaysByBase: [String: [DesktopStageDisplayInfo]]
    @Binding var liveVirtualScreensByBase: [String: [DesktopMachineVirtualScreen]]
    @Binding var pendingPhysicalDisplayId: String
    let onVirtualReleased: (String) -> Void

    func body(content: Content) -> some View {
        content
            .onChange(of: controlClient.displays) { _, nextDisplays in
                guard !isVirtualTarget, !nextDisplays.isEmpty else { return }
                physicalDisplaysByBase[basePhysicalTarget] = nextDisplays
                if !pendingPhysicalDisplayId.isEmpty, controlClient.connected {
                    let want = pendingPhysicalDisplayId
                    pendingPhysicalDisplayId = ""
                    if nextDisplays.contains(where: { $0.id == want }), controlClient.activeDisplayId != want {
                        _ = controlClient.sendSwitchDisplay(want)
                    }
                }
            }
            .onChange(of: controlClient.targetStateSeq) { _, _ in
                let st = controlClient.targetState.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if st == "stopped", isVirtualTarget {
                    onVirtualReleased(target)
                }
            }
            .task(id: "\(isActive)|\(windowVisible)|\(target)") {
                guard isActive, windowVisible else { return }
                let watchedTarget = target
                let watchedBase = basePhysicalTarget
                while !Task.isCancelled {
                    if let st = try? await hub.fetchDesktopState(watchedTarget) {
                        if let vsList = st.virtualScreens {
                            liveVirtualScreensByBase[watchedBase] = DesktopTargetHelpers.filterActiveVirtualScreens(vsList)
                        }
                        if DesktopTargetHelpers.isVirtualTarget(watchedTarget),
                           st.status?.virtual == true,
                           (st.status?.powerState ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "stopped" {
                            onVirtualReleased(watchedTarget)
                            break
                        }
                    }
                    try? await Task.sleep(nanoseconds: 5_000_000_000)
                }
            }
    }
}

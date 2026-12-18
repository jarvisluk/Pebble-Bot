// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopAudioClient.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
import AVFoundation
import Observation

/// Low-latency PCM Int16LE audio player powered by `AVAudioEngine` for V2 remote desktop audio.
public final class DesktopPCMAudioPlayer: @unchecked Sendable {
    private let queue = DispatchQueue(label: "com.pebble.desktopkit.audio.player", qos: .userInteractive)
    private let lock = NSLock()
    private var engine: AVAudioEngine?
    private var playerNode: AVAudioPlayerNode?
    private var format: AVAudioFormat?
    private var activeSampleRate: Double = 0
    private var activeChannels: AVAudioChannelCount = 0
    private var scheduledBuffers: Int = 0
    private var underrunCount: Int = 0
    private let maxQueuedBuffers: Int = 12
    private var active: Bool = false
    private var freeBuffers: [AVAudioPCMBuffer] = []
    private var poolGeneration: UInt64 = 0

    public init() {}

    deinit {
        stop()
    }

    public var underruns: Int {
        lock.lock()
        let v = underrunCount
        lock.unlock()
        return v
    }

    public func start() {
        lock.lock()
        active = true
        lock.unlock()
        queue.async { [weak self] in
            guard let self else { return }
            self.lock.lock()
            let stillActive = self.active
            if stillActive {
                self.underrunCount = 0
            }
            self.lock.unlock()
            guard stillActive else { return }
            #if os(iOS)
            let session = AVAudioSession.sharedInstance()
            try? session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
            try? session.setActive(true)
            #endif
        }
    }

    public func stop() {
        // Immediately mark inactive synchronously so any queued PCM frames abort in 0ms.
        lock.lock()
        active = false
        scheduledBuffers = 0
        poolGeneration &+= 1
        freeBuffers.removeAll(keepingCapacity: false)
        lock.unlock()
        queue.async { [weak self] in
            guard let self else { return }
            self.playerNode?.stop()
            self.engine?.stop()
            self.engine = nil
            self.playerNode = nil
            self.format = nil
            self.activeSampleRate = 0
            self.activeChannels = 0
            self.lock.lock()
            self.scheduledBuffers = 0
            self.freeBuffers.removeAll(keepingCapacity: false)
            self.lock.unlock()
        }
    }

    public func enqueue(header: DesktopV2AudioHeader, pcmPayload: Data) {
        guard !pcmPayload.isEmpty else { return }
        lock.lock()
        let isCurrentlyActive = active
        let currentQueued = scheduledBuffers
        lock.unlock()
        guard isCurrentlyActive, currentQueued < maxQueuedBuffers else { return }

        let sampleRate = Double(header.sampleRate)
        let channels = AVAudioChannelCount(max(1, header.channels))
        queue.async { [weak self] in
            guard let self else { return }
            self.lock.lock()
            let stillActive = self.active
            let queued = self.scheduledBuffers
            self.lock.unlock()
            guard stillActive else { return }
            if queued >= self.maxQueuedBuffers {
                self.lock.lock()
                self.underrunCount += 1
                self.lock.unlock()
                return
            }

            if self.engine == nil || self.activeSampleRate != sampleRate || self.activeChannels != channels {
                self.reconfigureEngine(sampleRate: sampleRate, channels: channels)
            }
            guard let fmt = self.format, let node = self.playerNode, let eng = self.engine else { return }
            let bytesPerFrame = Int(channels) * 2
            guard bytesPerFrame > 0 else { return }
            let frameCount = AVAudioFrameCount(pcmPayload.count / bytesPerFrame)
            guard frameCount > 0 else { return }
            let (buffer, poolGen) = self.acquireBuffer(format: fmt, frameCount: frameCount)
            guard let buffer, let floatData = buffer.floatChannelData else { return }
            buffer.frameLength = frameCount

            let chCount = Int(channels)
            let frames = Int(frameCount)
            Self.convertInt16LEToFloat32(from: pcmPayload, channels: chCount, frames: frames, into: floatData)

            if !eng.isRunning { try? eng.start() }
            if !node.isPlaying { node.play() }

            self.lock.lock()
            self.scheduledBuffers += 1
            self.lock.unlock()
            node.scheduleBuffer(buffer) { [weak self] in
                guard let self else { return }
                self.lock.lock()
                if self.scheduledBuffers > 0 { self.scheduledBuffers -= 1 }
                if self.active && self.poolGeneration == poolGen && self.freeBuffers.count < self.maxQueuedBuffers {
                    self.freeBuffers.append(buffer)
                }
                self.lock.unlock()
            }
        }
    }

    private func acquireBuffer(format: AVAudioFormat, frameCount: AVAudioFrameCount) -> (AVAudioPCMBuffer?, UInt64) {
        lock.lock()
        let gen = poolGeneration
        if let idx = freeBuffers.lastIndex(where: { $0.frameCapacity >= frameCount }) {
            let recycled = freeBuffers.remove(at: idx)
            lock.unlock()
            return (recycled, gen)
        }
        lock.unlock()
        return (AVAudioPCMBuffer(pcmFormat: format, frameCapacity: frameCount), gen)
    }

    internal static func convertInt16LEToFloat32(
        from pcmPayload: Data,
        channels chCount: Int,
        frames: Int,
        into floatData: UnsafePointer<UnsafeMutablePointer<Float>>
    ) {
        guard frames > 0, chCount > 0 else { return }
        pcmPayload.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            let scale: Float = 1.0 / 32768.0
            #if _endian(little)
            if (Int(bitPattern: base) & 1) == 0 {
                let i16 = base.assumingMemoryBound(to: Int16.self)
                if chCount == 2 {
                    let left = floatData[0]
                    let right = floatData[1]
                    var srcIdx = 0
                    for frame in 0..<frames {
                        left[frame] = Float(i16[srcIdx]) * scale
                        right[frame] = Float(i16[srcIdx + 1]) * scale
                        srcIdx &+= 2
                    }
                    return
                } else if chCount == 1 {
                    let mono = floatData[0]
                    for frame in 0..<frames {
                        mono[frame] = Float(i16[frame]) * scale
                    }
                    return
                }
            }
            #endif
            if chCount == 2 {
                let left = floatData[0]
                let right = floatData[1]
                var offset = 0
                for frame in 0..<frames {
                    let sL = Int16(littleEndian: base.loadUnaligned(fromByteOffset: offset, as: Int16.self))
                    let sR = Int16(littleEndian: base.loadUnaligned(fromByteOffset: offset + 2, as: Int16.self))
                    left[frame] = Float(sL) * scale
                    right[frame] = Float(sR) * scale
                    offset += 4
                }
            } else if chCount == 1 {
                let mono = floatData[0]
                var offset = 0
                for frame in 0..<frames {
                    let s = Int16(littleEndian: base.loadUnaligned(fromByteOffset: offset, as: Int16.self))
                    mono[frame] = Float(s) * scale
                    offset += 2
                }
            } else {
                var offset = 0
                for frame in 0..<frames {
                    for ch in 0..<chCount {
                        let s = Int16(littleEndian: base.loadUnaligned(fromByteOffset: offset, as: Int16.self))
                        floatData[ch][frame] = Float(s) * scale
                        offset += 2
                    }
                }
            }
        }
    }

    private func reconfigureEngine(sampleRate: Double, channels: AVAudioChannelCount) {
        playerNode?.stop()
        engine?.stop()
        let eng = AVAudioEngine()
        let node = AVAudioPlayerNode()
        guard let fmt = AVAudioFormat(
            commonFormat: .pcmFormatFloat32,
            sampleRate: sampleRate,
            channels: channels,
            interleaved: false
        ) else {
            return
        }
        eng.attach(node)
        eng.connect(node, to: eng.mainMixerNode, format: fmt)
        eng.prepare()
        try? eng.start()
        node.play()
        self.engine = eng
        self.playerNode = node
        self.format = fmt
        self.activeSampleRate = sampleRate
        self.activeChannels = channels
        self.lock.lock()
        self.scheduledBuffers = 0
        self.poolGeneration &+= 1
        self.freeBuffers.removeAll(keepingCapacity: true)
        self.lock.unlock()
    }
}

/// WebSocket audio client consuming `DesktopV2AudioHeader` + PCM frames from the remote desktop host.
@MainActor
@Observable
public final class DesktopAudioClient {
    public var connected: Bool = false
    public var isRunning: Bool = false
    public var lastError: String = ""

    @ObservationIgnored public var onTelemetry: ((_ level: String, _ category: String, _ message: String, _ fields: [String: String]) -> Void)?

    @ObservationIgnored private var task: URLSessionWebSocketTask?
    @ObservationIgnored private var taskDelegate: PebbleWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var generation: Int = 0
    @ObservationIgnored private let player = DesktopPCMAudioPlayer()
    @ObservationIgnored private var audioStartAt: TimeInterval = 0
    @ObservationIgnored private var firstFrameEmitted: Bool = false
    @ObservationIgnored private var lastSampleRate: UInt32 = 0
    @ObservationIgnored private var lastChannels: UInt8 = 0

    public init() {}

    deinit {
        receiveLoop?.cancel()
        pebbleCancelWebSocketAsync(task, delegate: taskDelegate)
        player.stop()
    }

    public func start(request: URLRequest) {
        stop()
        generation += 1
        let gen = generation
        isRunning = true
        lastError = ""
        audioStartAt = ProcessInfo.processInfo.systemUptime
        firstFrameEmitted = false
        lastSampleRate = 0
        lastChannels = 0
        player.start()

        let ws = PebbleWebSocketSession.shared.webSocketTask(with: request)
        ws.maximumMessageSize = 4 * 1024 * 1024
        let del = PebbleWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task === ws else { return }
                    self.connected = true
                }
            }
        )
        ws.delegate = del
        taskDelegate = del
        task = ws
        ws.resume()

        let audioPlayer = player
        receiveLoop = Task.detached(priority: .userInitiated) { [weak self, ws, audioPlayer] in
            var reportedFirstFrame = false
            var prevSampleRate: UInt32 = 0
            var prevChannels: UInt8 = 0
            while !Task.isCancelled {
                do {
                    let msg = try await ws.receive()
                    if Task.isCancelled { break }
                    if case .data(let data) = msg,
                       let parsed = try? DesktopV2AudioHeader.parse(data) {
                        audioPlayer.enqueue(header: parsed.header, pcmPayload: parsed.pcmPayload)
                        let hdr = parsed.header
                        if !reportedFirstFrame || hdr.sampleRate != prevSampleRate || hdr.channels != prevChannels {
                            reportedFirstFrame = true
                            prevSampleRate = hdr.sampleRate
                            prevChannels = hdr.channels
                            await MainActor.run { [weak self] in
                                guard let self, self.generation == gen, self.task === ws else { return }
                                self.lastSampleRate = hdr.sampleRate
                                self.lastChannels = hdr.channels
                                if !self.firstFrameEmitted {
                                    self.firstFrameEmitted = true
                                    let startMs = max(0, Int(((ProcessInfo.processInfo.systemUptime - self.audioStartAt) * 1000.0).rounded()))
                                    self.onTelemetry?("info", "perf", "desktop_audio_perf", [
                                        "audioStartMs": "\(startMs)",
                                        "underruns": "\(self.player.underruns)",
                                        "sampleRate": "\(hdr.sampleRate)",
                                        "channels": "\(hdr.channels)",
                                        "status": "started",
                                    ])
                                }
                            }
                        }
                    }
                } catch {
                    let errMsg = error.localizedDescription
                    await MainActor.run { [weak self] in
                        guard let self, self.generation == gen, self.task === ws else { return }
                        let startMs = max(0, Int(((ProcessInfo.processInfo.systemUptime - self.audioStartAt) * 1000.0).rounded()))
                        self.onTelemetry?("warn", "perf", "desktop_audio_perf", [
                            "audioStartMs": "\(startMs)",
                            "underruns": "\(self.player.underruns)",
                            "sampleRate": "\(self.lastSampleRate)",
                            "channels": "\(self.lastChannels)",
                            "status": "error",
                        ])
                        self.lastError = errMsg
                        self.connected = false
                        self.isRunning = false
                        self.player.stop()
                    }
                    break
                }
            }
        }
    }

    public func stop() {
        let wasRunning = isRunning
        generation &+= 1
        // 0ms synchronous state transition first so UI updates immediately.
        if connected { connected = false }
        if isRunning { isRunning = false }
        firstFrameEmitted = false
        receiveLoop?.cancel()
        receiveLoop = nil
        let wsToCancel = task
        let delToRelease = taskDelegate
        task = nil
        taskDelegate = nil
        if wasRunning {
            let startMs = max(0, Int(((ProcessInfo.processInfo.systemUptime - audioStartAt) * 1000.0).rounded()))
            let underruns = player.underruns
            onTelemetry?(underruns > 0 ? "warn" : "info", "perf", "desktop_audio_perf", [
                "audioStartMs": "\(startMs)",
                "underruns": "\(underruns)",
                "sampleRate": "\(lastSampleRate)",
                "channels": "\(lastChannels)",
                "status": "closed",
            ])
        }
        pebbleCancelWebSocketAsync(wsToCancel, delegate: delToRelease)
        player.stop()
    }
}

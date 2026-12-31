import AVFAudio
import Foundation

// Reproducible microbenchmark for Run 20261231e Apple Voice hot paths.
// Measures:
//   1. WavAudioEncoder.encodePCM16 (10s @ 16kHz = 160,000 samples)
//   2. WavAudioEncoder.encodePCM16 (2s @ 16kHz = 32,000 samples)
//   3. VoiceVadChunker.append (1000 x 1024-sample frames simulating ~21s audio tap)
//   4. VoiceAudioMeter.rmsLevel (1000 x 1024-sample Float frames)
//   5. VoiceAudioMeter.rmsLevel(from: AVAudioPCMBuffer) (1000 x 1024-sample buffers)
//
// Run with:
//   swiftc -O -parse-as-library \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Voice/VoiceSettings.swift \
//     apps/apple/Pebble/Voice/VoiceModelCatalog.swift \
//     apps/apple/Pebble/Voice/VoiceModelManager.swift \
//     apps/apple/Pebble/Voice/VoiceAudioCaptureSource.swift \
//     apps/apple/Pebble/Voice/SystemSpeechEngine.swift \
//     apps/apple/Pebble/Voice/LocalQwenASREngine.swift \
//     apps/apple/Pebble/Voice/CustomAPISpeechEngine.swift \
//     apps/apple/Pebble/Voice/VoiceInputController.swift \
//     apps/apple/Bench/Run20261231ePerfBench.swift \
//     -o /tmp/perf20261231e && /tmp/perf20261231e

#if os(macOS)
import AppKit
typealias PlatformImage = NSImage
#endif

var platformIsMacOS: Bool { true }
func platformIsModernAppleChip(physicalMemoryGB: Double) -> Bool { true }
func platformPrewarmVoiceAudioSession() {}
func platformActivateVoiceAudioSession() throws {}
func platformDeactivateVoiceAudioSession() {}

private func nowNs() -> UInt64 {
    var ts = timespec()
    clock_gettime(CLOCK_MONOTONIC, &ts)
    return UInt64(ts.tv_sec) * 1_000_000_000 + UInt64(ts.tv_nsec)
}

private func measureMs(_ label: String, iters: Int, _ body: () -> Int) {
    _ = body() // warmup
    let t0 = nowNs()
    var sink = 0
    for _ in 0..<iters {
        sink &+= body()
    }
    let dtMs = Double(nowNs() - t0) / 1_000_000.0
    let perIterUs = (dtMs * 1000.0) / Double(max(1, iters))
    print(String(format: "%-54s %8.2f ms (%7.2f us/iter, sink=%d)", (label as NSString).utf8String!, dtMs, perIterUs, sink))
}

@main
struct Run20261231ePerfBench {
    static func main() {
        // Pre-generate deterministic audio fixtures
        let samples160k: [Float] = (0..<160_000).map { i in
            sin(Float(i) * 0.05) * 0.65
        }
        let samples32k = Array(samples160k.prefix(32_000))

        // 1000 tap frames of 1024 samples: 2.5s speech, 0.7s silence repeating
        let speechFrame: [Float] = (0..<1024).map { sin(Float($0) * 0.1) * 0.2 }
        let silenceFrame: [Float] = Array(repeating: 0.0005, count: 1024)
        let pcmFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 16_000, channels: 1, interleaved: false)!
        let pcmSpeechBuf = AVAudioPCMBuffer(pcmFormat: pcmFormat, frameCapacity: 1024)!
        pcmSpeechBuf.frameLength = 1024
        if let dst = pcmSpeechBuf.floatChannelData?[0] {
            speechFrame.withUnsafeBufferPointer { src in
                dst.update(from: src.baseAddress!, count: 1024)
            }
        }

        // Baseline correctness sanity
        let wavCheck = WavAudioEncoder.encodePCM16(samples: [-1.5, -1.0, 0.0, 1.0, 1.5], sampleRate: 16_000)
        precondition(wavCheck.count == 44 + 10)
        let s0 = wavCheck.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 44, as: Int16.self).littleEndian }
        let s1 = wavCheck.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 46, as: Int16.self).littleEndian }
        let s2 = wavCheck.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 48, as: Int16.self).littleEndian }
        let s3 = wavCheck.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 50, as: Int16.self).littleEndian }
        let s4 = wavCheck.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 52, as: Int16.self).littleEndian }
        precondition(s0 == -32768 && s1 == -32768 && s2 == 0 && s3 == 32767 && s4 == 32767)

        print("Run 20261231e Apple Voice Microbenchmark")
        print(String(repeating: "-", count: 96))

        measureMs("WavAudioEncoder.encodePCM16 (160k samples / 10s)", iters: 50) {
            WavAudioEncoder.encodePCM16(samples: samples160k, sampleRate: 16_000).count
        }
        measureMs("WavAudioEncoder.encodePCM16 (32k samples / 2s)", iters: 200) {
            WavAudioEncoder.encodePCM16(samples: samples32k, sampleRate: 16_000).count
        }
        measureMs("VoiceVadChunker.append([Float], 1000x1024 frames)", iters: 50) {
            let chunker = VoiceVadChunker()
            var chunks = 0
            for i in 0..<1000 {
                let frame = (i % 50) < 38 ? speechFrame : silenceFrame
                if let c = chunker.append(frame) {
                    chunks &+= c.count
                }
            }
            return chunks
        }
        measureMs("VoiceVadChunker tap sim (zero-copy ptr, 1000x1024)", iters: 50) {
            let chunker = VoiceVadChunker()
            var chunks = 0
            guard let ptr = pcmSpeechBuf.floatChannelData?[0] else { return 0 }
            let count = Int(pcmSpeechBuf.frameLength)
            let speechPtr = UnsafeBufferPointer(start: ptr, count: count)
            return silenceFrame.withUnsafeBufferPointer { silPtr in
                for i in 0..<1000 {
                    let framePtr = (i % 50) < 38 ? speechPtr : silPtr
                    if let c = chunker.append(framePtr) {
                        chunks &+= c.count
                    }
                }
                return chunks
            }
        }
        measureMs("VoiceCallbackGate (1000 jitter/47Hz callbacks)", iters: 50) {
            let gate = VoiceCallbackGate()
            var emitted = 0
            var t: UInt64 = 1_000_000_000
            for i in 0..<1000 {
                let lvl = (i % 10 == 0) ? 0.5 : (0.5 + Double(i % 3) * 0.004)
                if gate.shouldEmitLevel(lvl, nowNs: t) { emitted &+= 1 }
                t &+= 21_333_333 // ~46.9 Hz tap rate
            }
            return emitted
        }
        measureMs("VoiceAudioMeter.rmsLevel([Float], 1000x1024)", iters: 50) {
            var acc = 0
            for _ in 0..<1000 {
                acc &+= Int(VoiceAudioMeter.rmsLevel(from: speechFrame) * 1000.0)
            }
            return acc
        }
        measureMs("VoiceAudioMeter.rmsLevel(AVAudioPCMBuffer, 1000x)", iters: 50) {
            var acc = 0
            for _ in 0..<1000 {
                acc &+= Int(VoiceAudioMeter.rmsLevel(from: pcmSpeechBuf) * 1000.0)
            }
            return acc
        }
    }
}

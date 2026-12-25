import Foundation

/// Minimal audio capture abstraction allowing unit tests to replay deterministic PCM fixtures
/// without opening a live microphone session.
protocol VoiceAudioCaptureSource: AnyObject {
    func start(
        onSamples: @escaping @Sendable ([Float]) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws
    func stop() async -> [Float]
    func cancel() async
}

struct WavAudioData: Equatable, Sendable {
    let sampleRate: Int
    let channels: Int
    let bitsPerSample: Int
    let samples: [Float]
}

enum WavFixtureError: LocalizedError, Sendable {
    case invalidHeader
    case unsupportedFormat(String)
    case truncatedData

    var errorDescription: String? {
        switch self {
        case .invalidHeader:
            return "Invalid RIFF/WAVE fixture header."
        case .unsupportedFormat(let detail):
            return "Unsupported WAV format: \(detail)"
        case .truncatedData:
            return "Truncated WAV fixture data."
        }
    }
}

/// Lightweight 16-bit mono PCM WAV fixture reader for deterministic voice tests.
enum WavFixtureReader {
    static func read(url: URL) throws -> WavAudioData {
        let data = try Data(contentsOf: url)
        return try read(data: data)
    }

    static func read(data: Data) throws -> WavAudioData {
        guard data.count >= 44 else {
            throw WavFixtureError.invalidHeader
        }
        let riff = String(decoding: data[0..<4], as: UTF8.self)
        let wave = String(decoding: data[8..<12], as: UTF8.self)
        guard riff == "RIFF", wave == "WAVE" else {
            throw WavFixtureError.invalidHeader
        }

        var offset = 12
        var audioFormat: UInt16?
        var channels: UInt16?
        var sampleRate: UInt32?
        var bitsPerSample: UInt16?
        var pcmRange: Range<Int>?

        while offset + 8 <= data.count {
            let chunkID = String(decoding: data[offset..<(offset + 4)], as: UTF8.self)
            let chunkSize = Int(readUInt32LE(data, at: offset + 4))
            let chunkDataStart = offset + 8
            let chunkDataEnd = chunkDataStart + chunkSize
            guard chunkDataEnd <= data.count else {
                throw WavFixtureError.truncatedData
            }

            if chunkID == "fmt " {
                guard chunkSize >= 16 else {
                    throw WavFixtureError.invalidHeader
                }
                audioFormat = readUInt16LE(data, at: chunkDataStart)
                channels = readUInt16LE(data, at: chunkDataStart + 2)
                sampleRate = readUInt32LE(data, at: chunkDataStart + 4)
                bitsPerSample = readUInt16LE(data, at: chunkDataStart + 14)
            } else if chunkID == "data" {
                pcmRange = chunkDataStart..<chunkDataEnd
            }

            // Chunks are padded to an even byte boundary.
            offset = chunkDataEnd + (chunkSize % 2)
        }

        guard let format = audioFormat,
              let ch = channels,
              let sr = sampleRate,
              let bps = bitsPerSample,
              let range = pcmRange else {
            throw WavFixtureError.invalidHeader
        }
        guard format == 1 else {
            throw WavFixtureError.unsupportedFormat("audioFormat=\(format), expected PCM (1)")
        }
        guard ch == 1 else {
            throw WavFixtureError.unsupportedFormat("channels=\(ch), expected mono (1)")
        }
        guard bps == 16 else {
            throw WavFixtureError.unsupportedFormat("bitsPerSample=\(bps), expected 16-bit")
        }
        guard range.count % 2 == 0 else {
            throw WavFixtureError.truncatedData
        }

        let sampleCount = range.count / 2
        var samples = [Float]()
        samples.reserveCapacity(sampleCount)
        var i = range.lowerBound
        while i < range.upperBound {
            let raw = Int16(bitPattern: readUInt16LE(data, at: i))
            samples.append(Float(raw) / 32768.0)
            i += 2
        }

        return WavAudioData(
            sampleRate: Int(sr),
            channels: Int(ch),
            bitsPerSample: Int(bps),
            samples: samples
        )
    }

    private static func readUInt16LE(_ data: Data, at offset: Int) -> UInt16 {
        UInt16(data[offset]) | (UInt16(data[offset + 1]) << 8)
    }

    private static func readUInt32LE(_ data: Data, at offset: Int) -> UInt32 {
        UInt32(data[offset])
            | (UInt32(data[offset + 1]) << 8)
            | (UInt32(data[offset + 2]) << 16)
            | (UInt32(data[offset + 3]) << 24)
    }
}

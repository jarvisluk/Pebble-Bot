// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleConnectProgressView.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Discrete connection phases for the unified 3-node Remote Desktop progress bar.
public enum PebbleConnectPhase: Int, Equatable, Sendable {
    /// Transport / QUIC / WebSocket handshake in progress.
    case handshake = 0
    /// Stream connected; initializing hardware decoder / waiting for first keyframe.
    case decoding = 1
    /// First video frame decoded and ready to reveal.
    case ready = 2

    public var progress: CGFloat {
        switch self {
        case .handshake: return 0.34
        case .decoding: return 0.78
        case .ready: return 1.0
        }
    }

    public var percentText: String {
        switch self {
        case .handshake: return "34%"
        case .decoding: return "78%"
        case .ready: return "100%"
        }
    }
}

/// Unified 3-node continuous Remote Desktop connection progress indicator for dark `--stage` canvases.
///
/// Replaces plain text loading states with a quiet 4pt progress track, 3 milestone nodes
/// (handshake -> decode -> first frame), a subtle sheen while advancing, and a crisp green
/// lock state as the first frame reveals.
public struct PebbleConnectProgressView: View {
    public let phase: PebbleConnectPhase
    public let label: String
    public let accentColor: Color
    public let inkColor: Color
    public let muteColor: Color
    public let readyColor: Color

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var sheenOffset: CGFloat = -1.0

    public init(
        phase: PebbleConnectPhase,
        label: String,
        accentColor: Color = Color(red: 0.353, green: 0.557, blue: 0.784), // #5A8EC8
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),    // #f3f1ee
        muteColor: Color = Color(red: 0.651, green: 0.627, blue: 0.604),   // #a6a09a
        readyColor: Color = Color(red: 0.188, green: 0.820, blue: 0.345)   // #30d158
    ) {
        self.phase = phase
        self.label = label
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.muteColor = muteColor
        self.readyColor = readyColor
    }

    private var fillColor: Color {
        phase == .ready ? readyColor : accentColor
    }

    public var body: some View {
        VStack(spacing: 10) {
            GeometryReader { geo in
                let width = max(geo.size.width, 1)
                let fillWidth = max(12, width * phase.progress)

                ZStack(alignment: .leading) {
                    // Track
                    Capsule()
                        .fill(inkColor.opacity(0.14))
                        .frame(height: 4)

                    // Animated progress fill + subtle moving sheen
                    Capsule()
                        .fill(fillColor)
                        .frame(width: fillWidth, height: 4)
                        .overlay {
                            if !reduceMotion && phase != .ready {
                                LinearGradient(
                                    colors: [.clear, Color.white.opacity(0.45), .clear],
                                    startPoint: .leading,
                                    endPoint: .trailing
                                )
                                .frame(width: max(28, fillWidth * 0.45))
                                .offset(x: sheenOffset * fillWidth)
                                .animation(.easeInOut(duration: 1.15).repeatForever(autoreverses: false), value: sheenOffset)
                            }
                        }
                        .clipShape(Capsule())
                        .animation(PebbleMotion.resolved(PebbleMotion.sheet, reduceMotion: reduceMotion), value: phase)

                    // 3 milestone nodes
                    HStack {
                        ForEach(0..<3, id: \.self) { idx in
                            nodeCircle(index: idx)
                            if idx < 2 {
                                Spacer(minLength: 0)
                            }
                        }
                    }
                }
                .frame(maxHeight: .infinity)
            }
            .frame(height: 16)

            HStack(spacing: 8) {
                Text(label)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: 8)
                Text(phase.percentText)
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(muteColor)
                    .pebbleNumericTransition()
            }
        }
        .frame(maxWidth: 240)
        .onAppear {
            guard !reduceMotion else { return }
            sheenOffset = 1.4
        }
    }

    @ViewBuilder
    private func nodeCircle(index: Int) -> some View {
        let isDone = index < phase.rawValue || phase == .ready
        let isActive = index == phase.rawValue && phase != .ready
        let fill: Color = isDone ? readyColor : (isActive ? accentColor : Color(red: 0.169, green: 0.161, blue: 0.153))
        let stroke: Color = isDone ? readyColor : (isActive ? inkColor : inkColor.opacity(0.26))

        Circle()
            .fill(fill)
            .overlay(Circle().stroke(stroke, lineWidth: 1.75))
            .frame(width: 8, height: 8)
            .scaleEffect(isActive ? 1.25 : 1.0)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: phase)
    }
}

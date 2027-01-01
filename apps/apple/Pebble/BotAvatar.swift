import SwiftUI
private struct PebblePressFX { var sx: Double; var sy: Double; var dy: Double; var eye: Double }
private func drawPebble(in ctx: inout GraphicsContext, size: CGSize, params P: PebbleParams, color: Color, eye: Color, t: Double, busy: Bool, fx: PebblePressFX? = nil, subBot: Bool = false, mood: PebbleMood? = nil) {
    let k = min(size.width, size.height) / 100.0
    if let fx { ctx.translateBy(x: 0, y: fx.dy * k); ctx.translateBy(x: 50 * k, y: 90 * k); ctx.scaleBy(x: fx.sx, y: fx.sy); ctx.translateBy(x: -50 * k, y: -90 * k) }
    let frame = pebbleFrame(P, t: t, busy: busy, gaze: PebbleGaze(eye: fx?.eye ?? 1.0), subBot: subBot, mood: mood); let scale = CGAffineTransform(scaleX: k, y: k); let bodyPath = Path(pebblePath(frame.corners, transform: scale)); var bodyCtx = ctx
    bodyCtx.translateBy(x: 50 * k, y: 50 * k)
    bodyCtx.rotate(by: .degrees(frame.bodyRotDeg))
    bodyCtx.translateBy(x: -50 * k, y: -50 * k)
    if subBot { bodyCtx.fill(bodyPath, with: .color(color.opacity(busy ? 0.22 : 0.15))); let strokeStyle = StrokeStyle(lineWidth: 8.0 * k, lineCap: .round, lineJoin: .round, dash: busy ? [] : [17.0 * k, 11.0 * k]); bodyCtx.stroke(bodyPath, with: .color(color.opacity(busy ? 1.0 : 0.88)), style: strokeStyle) } else { bodyCtx.fill(bodyPath, with: .color(color)) }
    let resolvedEye = subBot ? color.opacity(busy ? 1.0 : 0.90) : eye
    for e in frame.eyes { ctx.fill(Path(pebbleEyePath(e, transform: scale)), with: .color(resolvedEye)) }
}
private func drawWaitDot(in ctx: inout GraphicsContext, size: CGSize, busyColor: Color, bgColor: Color, t: Double, mood: PebbleMood?, subBot: Bool, subBotBusyCount: Int, reduceMotion: Bool) {
    guard !subBot, mood == .wait, subBotBusyCount == 0 else { return }
    let k = min(size.width, size.height) / 100.0
    let u = reduceMotion ? 0.5 : t.truncatingRemainder(dividingBy: 2.3) / 2.3
    let pop = (!reduceMotion && u < 0.38) ? (1.0 + 0.2 * abs(sin(u * Double.pi * 5.0))) : 1.0
    let r = 7.0 * k * pop
    let cx = 87.0 * k; let cy = 14.0 * k
    let dot = Path(ellipseIn: CGRect(x: cx - r, y: cy - r, width: r * 2, height: r * 2))
    ctx.stroke(dot, with: .color(bgColor), lineWidth: 3.5 * k)
    ctx.fill(dot, with: .color(busyColor))
}
struct BotAvatar: View {
    @Environment(\.palette) private var p; @Environment(\.accessibilityReduceMotion) private var reduceMotion; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubAppActive) private var appActive; @Environment(\.hubDesktopStageOccluded) private var desktopStageOccluded; @Environment(\.pebbleEnergyBudget) private var energyBudget; var id: String; var size: CGFloat; var index: Int = -1; var avatar: String? = nil; var color: String? = nil; var busy = false; var showBusyDot = true; var subBot = false; var mood: PebbleMood? = nil; var subBotBusyCount: Int = 0; var subBotWaiting = false; var interactive = false; var bounceTrigger: Int = 0; var isFocused: Bool = false; @State private var startTime = Date(); @State private var pressDown = false; @State private var pressT0: TimeInterval = 0; @State private var pressT1: TimeInterval = 0; @State private var pressActive = false
    @State private var clearTask: Task<Void, Never>?
    @State private var clockToken: UUID? = nil
    private func scheduleStopPress() { clearTask?.cancel(); clearTask = Task { try? await Task.sleep(for: .seconds(1.5)); if !Task.isCancelled && !pressDown { pressActive = false } } }
    private func pressEffect(at now: TimeInterval) -> PebblePressFX? { guard pressActive else { return nil }; let d = pressDown ? min(1.0, max(0.0, (now - pressT0) / 0.08)) : 0.0; let r = pressDown ? 0.0 : max(0.0, now - pressT1); if !pressDown && r > 1.4 { return nil }; let b = pressDown ? 0.0 : exp(-5.0 * r) * sin(r * 22.0); let hop = (!pressDown && r < 0.32) ? sin((r / 0.32) * .pi) : 0.0; let eye = pressDown ? 0.0 : (r < 0.14 ? r / 0.14 : 1.0); return PebblePressFX(sx: 1.0 + 0.08 * d - 0.07 * b, sy: 1.0 - 0.10 * d + 0.09 * b, dy: -5.0 * hop, eye: eye) }
    @ViewBuilder private func subBotSatellite(color: Color, t: Double) -> some View {
        let satSize = max(16, (size * 0.48).rounded())
        let satColor = subBotWaiting ? p.busy : color
        let dy: CGFloat = {
            guard !reduceMotion, windowVisible, appActive else { return 0 }
            if subBotWaiting {
                let u = t.truncatingRemainder(dividingBy: 2.3) / 2.3
                let hop: Double = (u >= 0.08 && u < 0.24) ? sin(((u - 0.08) / 0.16) * .pi) : ((u >= 0.24 && u < 0.38) ? sin(((u - 0.24) / 0.14) * .pi) * 0.72 : 0)
                return CGFloat(-3.4 * hop)
            }
            return CGFloat(-2.5 * sin(t * 2.4))
        }()
        let rotDeg: Double = (!reduceMotion && windowVisible && appActive && !subBotWaiting) ? sin(t * 1.6) * 4.0 : 0.0
        Canvas { ctx, sz in
            let s = min(sz.width, sz.height) / 36.0
            if subBotBusyCount > 1 {
                let back = Path(roundedRect: CGRect(x: 10 * s, y: 3 * s, width: 20 * s, height: 20 * s), cornerRadius: 8.5 * s)
                ctx.fill(back, with: .color(p.page))
                ctx.stroke(back, with: .color(satColor.opacity(0.65)), lineWidth: 2.6 * s)
            }
            let cut = Path(roundedRect: CGRect(x: 4 * s, y: 9 * s, width: 24 * s, height: 24 * s), cornerRadius: 10 * s)
            ctx.fill(cut, with: .color(p.page))
            let body = Path(roundedRect: CGRect(x: 6 * s, y: 11 * s, width: 20 * s, height: 20 * s), cornerRadius: 8.5 * s)
            ctx.fill(body, with: .color(satColor.opacity(0.22)))
            ctx.stroke(body, with: .color(satColor), lineWidth: 3.2 * s)
            let eyeL = Path(ellipseIn: CGRect(x: 11.5 * s, y: 18.8 * s, width: 3.4 * s, height: 3.4 * s))
            let eyeR = Path(ellipseIn: CGRect(x: 17.5 * s, y: 18.8 * s, width: 3.4 * s, height: 3.4 * s))
            ctx.fill(eyeL, with: .color(satColor))
            ctx.fill(eyeR, with: .color(satColor))
        }
        .frame(width: satSize, height: satSize)
        .rotationEffect(.degrees(rotDeg))
        .offset(x: 3, y: 3 + dy)
    }
    @ViewBuilder private func busyOverlay(blob: Color, t: Double) -> some View {
        if !subBot && subBotBusyCount > 0 {
            subBotSatellite(color: blob, t: t)
        }
    }
    var body: some View {
        let colorHex = botColorHex(id, index, custom: color)
        let blob = Color(hex: colorHex)
        let kind = normalizePebbleAvatar(avatar)
        let seed = resolvePebbleSeed(id: id, avatar: avatar)
        let params = pebbleParams(seed)
        let moving = busy || mood != nil || subBotBusyCount > 0
        let visible = windowVisible && appActive && !desktopStageOccluded
        let energyAllows = energyBudget.allowsPrimaryAnimation
        let canAnimate = size > 28 && isFocused && visible && !reduceMotion && energyAllows && (pressActive || moving)
        Group {
            if canAnimate {
                let clockTime = energyBudget.clock.currentTime
                let t = max(0.0, clockTime - startTime.timeIntervalSinceReferenceDate)
                let fx = pressEffect(at: clockTime)
                Canvas { ctx, sz in
                    drawPebble(in: &ctx, size: sz, params: params, color: blob, eye: p.eye, t: t, busy: busy, fx: fx, subBot: subBot, mood: mood)
                    if showBusyDot { drawWaitDot(in: &ctx, size: sz, busyColor: p.busy, bgColor: p.page, t: t, mood: mood, subBot: subBot, subBotBusyCount: subBotBusyCount, reduceMotion: reduceMotion) }
                }
                .overlay(alignment: .bottomTrailing) { busyOverlay(blob: blob, t: t) }
                .frame(width: size, height: size)
                .drawingGroup()
            } else if showBusyDot && !subBot && mood == .wait && subBotBusyCount == 0 || (!subBot && subBotBusyCount > 0) || subBot || busy || mood != nil {
                Canvas { ctx, sz in
                    drawPebble(in: &ctx, size: sz, params: params, color: blob, eye: p.eye, t: 0, busy: busy, fx: nil, subBot: subBot, mood: mood)
                    if showBusyDot { drawWaitDot(in: &ctx, size: sz, busyColor: p.busy, bgColor: p.page, t: 0, mood: mood, subBot: subBot, subBotBusyCount: subBotBusyCount, reduceMotion: true) }
                }
                .overlay(alignment: .bottomTrailing) { busyOverlay(blob: blob, t: 0) }
                .frame(width: size, height: size)
            } else {
                StaticPebbleAvatarView(id: id, size: size, index: index, avatar: kind, colorHex: colorHex, eyeColor: p.eye)
                    .equatable()
            }
        }
        .frame(width: size, height: size)
        .modifier(PebbleInteractivePressModifier(enabled: interactive) { triggerBounce() })
        .onChange(of: bounceTrigger) { _, _ in triggerBounce() }
        .onChange(of: canAnimate, initial: true) { _, active in
            syncClockSubscription(active: active)
        }
        .onChange(of: windowVisible) { _, vis in
            if !vis {
                clearTask?.cancel(); pressDown = false; pressActive = false
                syncClockSubscription(active: false)
            }
        }
        .onDisappear {
            syncClockSubscription(active: false)
        }
        .accessibilityHidden(true)
    }
    private func syncClockSubscription(active: Bool) {
        if active {
            if clockToken == nil {
                clockToken = energyBudget.clock.subscribe()
                SyncPerfSignposts.event(SyncPerfSignposts.avatarAnimationActive)
            }
        } else if let token = clockToken {
            energyBudget.clock.unsubscribe(token)
            clockToken = nil
        }
    }
    private func triggerBounce() { guard windowVisible, !reduceMotion, energyBudget.allowsPrimaryAnimation else { return }; clearTask?.cancel(); pressDown = false; pressT1 = Date().timeIntervalSinceReferenceDate; pressActive = true; scheduleStopPress() }
}
private struct PebbleInteractivePressModifier: ViewModifier {
    var enabled: Bool; var onTap: () -> Void
    @ViewBuilder func body(content: Content) -> some View {
        if enabled {
            content
                .contentShape(Rectangle()).simultaneousGesture(TapGesture().onEnded { onTap() })
        } else { content }
    }
}
private let botAvatarMenuImageCache: NSCache<NSString, PlatformImage> = {
    let c = NSCache<NSString, PlatformImage>(); c.countLimit = 128
    return c
}()
func clearBotAvatarMenuImageCache() { botAvatarMenuImageCache.removeAllObjects() }
@MainActor func botAvatarMenuImage(id: String, size: CGFloat = 18, index: Int = -1, avatar: String? = nil, color: String? = nil, eye: Color = Color(hex: "#1c1917")) -> PlatformImage? {
    let hex = botColorHex(id, index, custom: color); let kind = normalizePebbleAvatar(avatar); let key = "\(id)|\(index)|\(kind)|\(hex)|\(Int(size.rounded()))" as NSString
    if let cached = botAvatarMenuImageCache.object(forKey: key) { return cached }
    let blob = Color(hex: hex); let seed = resolvePebbleSeed(id: id, avatar: avatar); let params = pebbleParams(seed)
    let rendered = platformRenderAvatarMenuImage(size: size) {
        Canvas { ctx, sz in drawPebble(in: &ctx, size: sz, params: params, color: blob, eye: eye, t: 0, busy: false, fx: nil) }
    }
    if let rendered { botAvatarMenuImageCache.setObject(rendered, forKey: key) }
    return rendered
}
private struct StaticPebbleAvatarView: View, Equatable {
    let id: String
    let size: CGFloat
    let index: Int
    let avatar: String
    let colorHex: String
    let eyeColor: Color

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.id == rhs.id && lhs.size == rhs.size && lhs.index == rhs.index && lhs.avatar == rhs.avatar && lhs.colorHex == rhs.colorHex && lhs.eyeColor == rhs.eyeColor
    }

    var body: some View {
        let blob = Color(hex: colorHex)
        let params = pebbleParams(resolvePebbleSeed(id: id, avatar: avatar))
        Canvas { ctx, sz in
            drawPebble(in: &ctx, size: sz, params: params, color: blob, eye: eyeColor, t: 0, busy: false, fx: nil)
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}
struct BotAppearancePicker: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var botId: String; var index: Int = -1; @Binding var avatar: String; @Binding var color: String; var accent: Color? = nil; private var effectiveAvatar: String { normalizePebbleAvatar(avatar) }; private var effectiveHex: String { botColorHex(botId, index, custom: color) }; private var hasCustom: Bool { !effectiveAvatar.isEmpty || normalizeBotHex(color) != nil }; @State private var selectionFeedback = 0; @State private var candidates: [String] = Self.makeCandidates()
    private static func makeCandidates() -> [String] { (0..<7).map { _ in randomPebbleAvatar() } }
    private var avatarOptions: [String] {
        let current = effectiveAvatar
        if current.isEmpty || candidates.contains(current) { return [""] + candidates }
        return [""] + [current] + candidates.prefix(6)
    }
    var body: some View {
        let ring = accent ?? p.accent
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(hub.t("avatarShape")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                Spacer()
                if hasCustom {
                    Button {
                        selectionFeedback += 1; avatar = ""
                        color = ""
                    } label: { Text(hub.t("resetDefault")).hubCompactPillHitTarget() }.font(AppFont.font(.secondary)).buttonStyle(.borderless)
                }
                Button { candidates = Self.makeCandidates() } label: { Label(hub.t("avShuffle"), systemImage: "shuffle").hubCompactPillHitTarget() }.font(AppFont.font(.secondary)).buttonStyle(.borderless)
            }
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 4), spacing: 8) {
                ForEach(avatarOptions, id: \.self) { kind in
                    let active = effectiveAvatar == kind
                    Button {
                        selectionFeedback += 1
                        avatar = kind
                    } label: { StaticPebbleAvatarView(id: botId, size: 36, index: index, avatar: kind, colorHex: effectiveHex, eyeColor: p.eye).equatable().frame(maxWidth: .infinity, minHeight: platformMinHitTarget).padding(.vertical, 6).background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 10, style: .continuous) .stroke(active ? ring : .clear, lineWidth: 1.5)).contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous)) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t(kind.isEmpty ? "avBlob" : "avGenerated")).accessibilityAddTraits(active ? .isSelected : [])
                }
            }
            Text(hub.t("botColorLabel")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
            FlowLayout(spacing: 4) {
                ForEach(botColors, id: \.self) { hex in
                    let active = normalizeBotHex(color) == hex
                    Button {
                        selectionFeedback += 1
                        color = hex
                    } label: {
                        Circle().fill(Color(hex: hex)).frame(width: 28, height: 28)
                            .overlay {
                                if active { Image(systemName: "checkmark").font(AppFont.font(.caption, weight: .bold)).dynamicTypeSize(...DynamicTypeSize.large).foregroundStyle(contrastText(hex)).accessibilityHidden(true) }
                            }.frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hex).help(hex).accessibilityAddTraits(active ? .isSelected : [])
                }
                ColorPicker(hub.t("botColorLabel"), selection: Binding(
                    get: { Color(hex: effectiveHex) },
                    set: {
                        if let h = colorToHex($0) { selectionFeedback += 1; color = h }
                    }
                ), supportsOpacity: false).labelsHidden().frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            }.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        }.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading).padding(.vertical, 4).sensoryFeedback(.selection, trigger: selectionFeedback)
    }
}

import CoreGraphics
import Foundation

let pebbleLegacySeeds: [String: String] = [
    "pebble-1": "pebble-v6",
    "pebble-2": "pebble-v1",
    "pebble-3": "pebble-v30",
    "pebble-4": "pebble-v11",
    "pebble-5": "pebble-v21",
    "pebble-6": "pebble-v17",
    "pebble-7": "pebble-v15",
]

private let pebbleLegacyAliases: [String: String] = [
    "squircle": "pebble-1",
    "cat": "pebble-2",
    "bear": "pebble-3",
    "cloud": "pebble-4",
    "ghost": "pebble-5",
    "star": "pebble-6",
    "sprout": "pebble-7",
]

private let pebbleTokenChars = Array("abcdefghijklmnopqrstuvwxyz0123456789")

private func isCustomPebbleAvatar(_ s: String) -> Bool {
    guard s.hasPrefix("pebble:") else { return false }
    let token = s.unicodeScalars.dropFirst(7)
    guard token.count >= 4, token.count <= 24 else { return false }
    return token.allSatisfy { ("a"..."z").contains($0) || ("0"..."9").contains($0) }
}

func normalizePebbleAvatar(_ avatar: String?) -> String {
    let s = (avatar ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if s.isEmpty || s == "blob" { return "" }
    if let alias = pebbleLegacyAliases[s] { return alias }
    if pebbleLegacySeeds[s] != nil || isCustomPebbleAvatar(s) { return s }
    return ""
}

func resolvePebbleSeed(id: String, avatar: String?) -> String {
    let kind = normalizePebbleAvatar(avatar)
    if kind.isEmpty { return id.isEmpty ? "?" : id }
    return pebbleLegacySeeds[kind] ?? kind
}

func randomPebbleAvatar() -> String {
    var token = ""
    for _ in 0..<8 {
        token.append(pebbleTokenChars.randomElement() ?? "a")
    }
    return "pebble:" + token
}

func pebbleHash(_ s: String) -> UInt32 {
    var h: UInt32 = 2166136261
    for c in s.unicodeScalars {
        h = (h ^ c.value) &* 16777619
    }
    return h
}

struct PebbleRandom {
    private var a: UInt32
    init(seed: UInt32) { a = seed }
    mutating func next() -> Double {
        a = a &+ 0x6d2b79f5
        var t = a
        t = (t ^ (t >> 15)) &* (t | 1)
        t ^= t &+ ((t ^ (t >> 7)) &* (t | 61))
        return Double(t ^ (t >> 14)) / 4294967296.0
    }
}

enum PebbleShape {
    static func radius(_ n: Int) -> Double {
        switch n {
        case 4: 49
        case 5: 46
        default: 45
        }
    }
    static let radialJitter = 0.7
    static let angleJitter = 0.45
    static let maxAspect = 1.25
    static let area = 4223.0
    static let curveSteps = 16
}

struct PebblePoint: Equatable, Sendable {
    var x: Double
    var y: Double
}

struct PebbleCorner: Equatable, Sendable {
    var ax: Double
    var ay: Double
    var vx: Double
    var vy: Double
    var bx: Double
    var by: Double
}

struct PebbleEye: Equatable, Sendable {
    var x: Double
    var y: Double
    var width: Double
    var height: Double
    var rx: Double
    var cx: Double
    var cy: Double
    var lean: Double
}

struct PebbleGaze: Equatable, Sendable {
    var k: Double = 0
    var gx: Double = 0
    var gy: Double = 0
    var eye: Double = 1
}

struct PebbleParams: Sendable {
    var n: Int
    var outline: [PebblePoint]
    var corner: Double
    var tilt: Double
    var side: Double
    var breath: Double
    var blinkEvery: Double
    var blinkOff: Double
    var lookEvery: Double
    var lookOff: Double
    var lookSeed: UInt32
    var bob: Double
}

struct PebbleFrame: Sendable {
    var corners: [PebbleCorner]
    var bodyRotDeg: Double
    var eyes: [PebbleEye]
}

private func pebbleLerp(_ a: Double, _ b: Double, _ t: Double) -> Double { a + (b - a) * t }

private func pickSides(_ q: Double) -> Int {
    if q < 0.6 { return 4 }
    if q < 0.85 { return 5 }
    return 6
}

private func smoothCorner(_ n: Int, _ corner: Double) -> Double {
    if n == 5 { return corner + (0.5 - corner) * 0.6 }
    if n == 6 { return 0.5 }
    return corner
}

private func cornersOf(_ v: [PebblePoint], _ c: Double) -> [PebbleCorner] {
    let n = v.count
    return v.indices.map { i in
        let p = v[i]
        let prev = v[(i - 1 + n) % n]
        let next = v[(i + 1) % n]
        return PebbleCorner(
            ax: p.x + (prev.x - p.x) * c,
            ay: p.y + (prev.y - p.y) * c,
            vx: p.x,
            vy: p.y,
            bx: p.x + (next.x - p.x) * c,
            by: p.y + (next.y - p.y) * c
        )
    }
}

private func curvePoints(_ v: [PebblePoint], _ c: Double) -> [PebblePoint] {
    let steps = PebbleShape.curveSteps
    var pts: [PebblePoint] = []
    pts.reserveCapacity(v.count * steps)
    for q in cornersOf(v, c) {
        for k in 0..<steps {
            let t = Double(k) / Double(steps)
            let u = 1 - t
            pts.append(PebblePoint(
                x: u * u * q.ax + 2 * u * t * q.vx + t * t * q.bx,
                y: u * u * q.ay + 2 * u * t * q.vy + t * t * q.by
            ))
        }
    }
    return pts
}

private func moments(_ pts: [PebblePoint]) -> (area: Double, cx: Double, cy: Double) {
    var a = 0.0
    var cx = 0.0
    var cy = 0.0
    for i in pts.indices {
        let p0 = pts[i]
        let p1 = pts[(i + 1) % pts.count]
        let c = p0.x * p1.y - p1.x * p0.y
        a += c
        cx += (p0.x + p1.x) * c
        cy += (p0.y + p1.y) * c
    }
    return (abs(a / 2), cx / (3 * a), cy / (3 * a))
}

private func baseOutline(_ n: Int, _ verts: [(s: Double, d: Double)], _ rot0: Double, _ sx: Double, _ corner: Double) -> [PebblePoint] {
    var v = verts.enumerated().map { i, vert -> PebblePoint in
        let a = rot0 + (Double(i) / Double(n)) * Double.pi * 2 + vert.d * PebbleShape.angleJitter
        let r = PebbleShape.radius(n) * (1 + (vert.s - 1) * PebbleShape.radialJitter)
        return PebblePoint(x: cos(a) * r * sx, y: (sin(a) * r) / sx)
    }
    let pts = curvePoints(v, corner)
    let xs = pts.map(\.x)
    let ys = pts.map(\.y)
    let w = (xs.max() ?? 0) - (xs.min() ?? 0)
    let h = (ys.max() ?? 0) - (ys.min() ?? 0)
    let limit = PebbleShape.maxAspect
    if w > h * limit {
        let k = (h * limit) / w
        v = v.map { PebblePoint(x: $0.x * k, y: $0.y) }
    } else if h > w * limit {
        let k = (w * limit) / h
        v = v.map { PebblePoint(x: $0.x, y: $0.y * k) }
    }
    let m = moments(curvePoints(v, corner))
    let k = (PebbleShape.area / m.area).squareRoot()
    return v.map { PebblePoint(x: ($0.x - m.cx) * k, y: ($0.y - m.cy) * k) }
}

private final class PebbleParamsBox {
    let value: PebbleParams
    init(_ value: PebbleParams) { self.value = value }
}

private let pebbleParamsCache: NSCache<NSString, PebbleParamsBox> = {
    let c = NSCache<NSString, PebbleParamsBox>()
    c.countLimit = 256
    return c
}()

func pebbleParams(_ id: String) -> PebbleParams {
    let key = id.isEmpty ? "?" : id
    if let cached = pebbleParamsCache.object(forKey: key as NSString) {
        return cached.value
    }
    var r = PebbleRandom(seed: pebbleHash(key))
    let n = pickSides(r.next())
    var verts: [(s: Double, d: Double)] = []
    verts.reserveCapacity(n)
    for _ in 0..<n {
        let s = 0.86 + r.next() * 0.24
        let d = (r.next() - 0.5) * 0.35
        _ = r.next()
        verts.append((s, d))
    }
    _ = r.next()
    let sign: Double = r.next() < 0.5 ? -1 : 1
    let tilt = (sign * pebbleLerp(6, 12, r.next())) / 57.3
    _ = r.next()
    let rot0 = Double.pi / 2 - Double.pi / Double(n)
    let sx = pebbleLerp(0.92, 1.1, r.next())
    let corner = smoothCorner(n, pebbleLerp(0.34, 0.45, r.next()))
    let outline = baseOutline(n, verts, rot0, sx, corner)
    let breath = 0.5 + r.next() * 0.4
    let blinkEvery = 2.8 + r.next() * 3.5
    let blinkOff = r.next() * 10
    let lookEvery = 2.2 + r.next() * 3
    let lookOff = r.next() * 10
    let bob = r.next() * 6.28
    let built = PebbleParams(
        n: n,
        outline: outline,
        corner: corner,
        tilt: tilt,
        side: -sign,
        breath: breath,
        blinkEvery: blinkEvery,
        blinkOff: blinkOff,
        lookEvery: lookEvery,
        lookOff: lookOff,
        lookSeed: pebbleHash(key + "#l"),
        bob: bob
    )
    pebbleParamsCache.setObject(PebbleParamsBox(built), forKey: key as NSString)
    return built
}

enum PebbleMood: String, CaseIterable, Sendable {
    case think, read, write, run, reply, wait
}

private let pebbleMoodToolWords: [(PebbleMood, [String])] = [
    (.write, ["edit", "write", "patch", "replace", "insert", "create", "apply", "notebook", "rename", "move", "delete", "remove"]),
    (.run, ["bash", "shell", "exec", "command", "terminal", "run", "process", "script", "test", "build", "install"]),
    (.read, ["read", "view", "cat", "open", "grep", "search", "find", "glob", "list", "ls", "fetch", "web", "browse", "get", "query", "lookup", "inspect", "scan"]),
]

func pebbleMoodFor(tool: String?, interimKind: String?, waiting: Bool) -> PebbleMood {
    if waiting { return .wait }
    if interimKind == "prose" { return .reply }
    let name = (tool ?? "").lowercased()
    if name.isEmpty { return .think }
    for (mood, words) in pebbleMoodToolWords where words.contains(where: { name.contains($0) }) {
        return mood
    }
    return .run
}

private struct PebblePose {
    var lx: Double
    var ly: Double
    var bob: Double
    var rot: Double
    var eye: Double
}

private func moodPose(_ p: PebbleParams, _ t: Double, _ mood: PebbleMood) -> PebblePose {
    switch mood {
    case .think:
        return PebblePose(lx: p.side * 5 + sin(t * 0.8) * 1.5, ly: -4.5 + sin(t * 1.1) * 0.6, bob: sin(t * 1.2 + p.bob) * 0.6, rot: sin(t * 0.7) * 4, eye: 0.92)
    case .read:
        let ph = (t / 1.6).truncatingRemainder(dividingBy: 1)
        let line = Int(floor(t / 1.6)) % 3
        let lx = ph < 0.82 ? pebbleLerp(-6, 6, ph / 0.82) : pebbleLerp(6, -6, (ph - 0.82) / 0.18)
        return PebblePose(lx: lx, ly: 1 + Double(line) * 1.4, bob: sin(t * 1.2 + p.bob) * 0.4, rot: sin(t * 0.6 + p.bob) * 1.5, eye: 0.95)
    case .write:
        return PebblePose(lx: sin(t * 2.4) * 2.5, ly: 4.2, bob: -abs(sin(t * 6.5)) * 0.9, rot: sin(t * 6.5) * 1.2, eye: 0.82)
    case .run:
        return PebblePose(lx: sin(t * 2.2) * 3, ly: -1.5, bob: -abs(sin(t * 5.2)) * 2.6, rot: sin(t * 5.2) * 2.5, eye: 0.78)
    case .reply:
        return PebblePose(lx: sin(t * 1.3) * 1.5, ly: sin(t * 3.2) * 1.2 - 0.5, bob: sin(t * 3.2) * 0.8, rot: sin(t * 1.6) * 2, eye: 1)
    case .wait:
        let ph = (t / 2.2).truncatingRemainder(dividingBy: 1)
        let hop = ph < 0.22 ? sin((ph / 0.22) * Double.pi) : 0
        return PebblePose(lx: 0, ly: -1 - hop * 1.5, bob: -hop * 3.2, rot: sin(t * 0.6 + p.bob) * 1.5, eye: 1.08)
    }
}

private func lookTarget(_ p: PebbleParams, _ i: Int) -> (Double, Double) {
    var q = PebbleRandom(seed: p.lookSeed ^ (UInt32(truncatingIfNeeded: i &+ 1) &* 2654435761))
    let r1 = q.next()
    let r2 = q.next()
    let r3 = q.next()
    return (p.side * (3 + r1 * 6) - (r2 < 0.2 ? p.side * 8 : 0), -2 + r3 * 4)
}

func pebbleFrame(_ p: PebbleParams, t: Double, busy: Bool, gaze g: PebbleGaze = PebbleGaze(), subBot: Bool = false, mood: PebbleMood? = nil) -> PebbleFrame {
    let pose = mood.map { moodPose(p, t, $0) }
    let breathe = 1 + 0.018 * sin(t * p.breath * Double.pi * (busy || pose != nil ? 2.6 : 1))
    let bobY = pose?.bob ?? sin(t * 1.2 + p.bob) * (busy ? 1.2 : 0.6)
    let scale = (subBot ? 0.84 : 1) * breathe
    let v = p.outline.map { PebblePoint(x: 50 + $0.x * scale, y: 50 + bobY + $0.y * scale) }
    let c = subBot ? min(0.5, max(0.4, p.corner)) : p.corner

    let bp = (t + p.blinkOff).truncatingRemainder(dividingBy: p.blinkEvery) / p.blinkEvery
    let blink = t > 0 && bp > 0.965 ? max(0.12, abs(cos(((bp - 0.965) / 0.035) * Double.pi))) : 1

    var lx: Double
    var ly: Double
    if let pose {
        lx = pose.lx
        ly = pose.ly
    } else if busy {
        lx = sin(t * 4.5) * 7
        ly = -1
    } else {
        let seg = (t + p.lookOff) / p.lookEvery
        let k = floor(seg)
        let f = seg - k
        let a = lookTarget(p, Int(k))
        let b = lookTarget(p, Int(k) + 1)
        let e = f < 0.85 ? 0 : (1 - cos(((f - 0.85) / 0.15) * Double.pi)) / 2
        lx = pebbleLerp(a.0, b.0, e)
        ly = pebbleLerp(a.1, b.1, e)
    }
    lx = pebbleLerp(lx, g.gx, g.k) * (subBot ? 0.85 : 1)
    ly = pebbleLerp(ly, g.gy, g.k) * (subBot ? 0.85 : 1)

    let w = subBot ? 4.4 : 5
    let h = (subBot ? 7.6 : 9.5) * max(0.12, blink * g.eye * (pose?.eye ?? 1)) * (1 + 0.08 * g.k)
    let gap = subBot ? 17.6 : 19
    let lean = -p.side * (subBot ? 10 : 14) * (1 - g.k)
    let ex = 50 + lx
    let ey = (subBot ? 48.5 : 47) + bobY + ly
    func eye(_ cx: Double) -> PebbleEye {
        PebbleEye(x: cx - w, y: ey - h, width: w * 2, height: h * 2, rx: min(w, h), cx: cx, cy: ey, lean: lean)
    }
    return PebbleFrame(
        corners: cornersOf(v, c),
        bodyRotDeg: p.tilt * 57.3 + (pose?.rot ?? sin(t * 0.6 + p.bob) * (busy ? 3 : 1.5)),
        eyes: [eye(ex - gap / 2), eye(ex + gap / 2)]
    )
}

func pebblePath(_ corners: [PebbleCorner], transform: CGAffineTransform = .identity) -> CGPath {
    let path = CGMutablePath()
    for (i, q) in corners.enumerated() {
        let a = CGPoint(x: q.ax, y: q.ay)
        if i == 0 {
            path.move(to: a, transform: transform)
        } else {
            path.addLine(to: a, transform: transform)
        }
        path.addQuadCurve(to: CGPoint(x: q.bx, y: q.by), control: CGPoint(x: q.vx, y: q.vy), transform: transform)
    }
    path.closeSubpath()
    return path
}

func pebbleEyePath(_ eye: PebbleEye, transform: CGAffineTransform = .identity) -> CGPath {
    let rad = eye.lean * Double.pi / 180
    var t = CGAffineTransform(translationX: eye.cx, y: eye.cy).rotated(by: rad).concatenating(transform)
    let rect = CGRect(x: -eye.width / 2, y: -eye.height / 2, width: eye.width, height: eye.height)
    let r = min(eye.rx, eye.width / 2, eye.height / 2)
    return CGPath(roundedRect: rect, cornerWidth: r, cornerHeight: r, transform: &t)
}

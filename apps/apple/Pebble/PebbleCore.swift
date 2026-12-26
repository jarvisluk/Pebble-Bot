// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleCore.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import CoreGraphics
import Foundation

public let pebbleLegacySeeds: [String: String] = ["pebble-1": "pebble-v6", "pebble-2": "pebble-v37", "pebble-3": "pebble-v30", "pebble-4": "pebble-v11", "pebble-5": "pebble-v21", "pebble-6": "pebble-v17", "pebble-7": "pebble-v15"]
private let pebbleLegacyAliases: [String: String] = ["squircle": "pebble-1", "cat": "pebble-2", "bear": "pebble-3", "cloud": "pebble-4", "ghost": "pebble-5", "star": "pebble-6", "sprout": "pebble-7"]
private let pebbleTokenChars = Array("abcdefghijklmnopqrstuvwxyz0123456789")

private func isCustomPebbleAvatar(_ s: String) -> Bool {
    guard s.hasPrefix("pebble:") else { return false }; let token = s.unicodeScalars.dropFirst(7); guard token.count >= 4, token.count <= 24 else { return false }; return token.allSatisfy { ("a"..."z").contains($0) || ("0"..."9").contains($0) }
}
public func normalizePebbleAvatar(_ avatar: String?) -> String {
    let s = (avatar ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if s.isEmpty || s == "blob" { return "" }; if let alias = pebbleLegacyAliases[s] { return alias }; if pebbleLegacySeeds[s] != nil || isCustomPebbleAvatar(s) { return s }; return ""
}
public func resolvePebbleSeed(id: String, avatar: String?) -> String {
    let kind = normalizePebbleAvatar(avatar); if kind.isEmpty { return id.isEmpty ? "?" : id }; return pebbleLegacySeeds[kind] ?? kind
}
public func randomPebbleAvatar() -> String {
    var token = ""; for _ in 0..<8 { token.append(pebbleTokenChars.randomElement() ?? "a") }; return "pebble:" + token
}
public func pebbleHash(_ s: String) -> UInt32 {
    var h: UInt32 = 2166136261; for c in s.unicodeScalars { h = (h ^ c.value) &* 16777619 }; return h
}
public struct PebbleRandom: Sendable {
    private var a: UInt32
    public init(seed: UInt32) { a = seed }
    public mutating func next() -> Double {
        a = a &+ 0x6d2b79f5; var t = a; t = (t ^ (t >> 15)) &* (t | 1); t ^= t &+ ((t ^ (t >> 7)) &* (t | 61)); return Double(t ^ (t >> 14)) / 4294967296.0
    }
}
public enum PebbleShape {
    public static func radius(_ n: Int) -> Double {
        switch n {
        case 4: 49
        case 5: 46
        default: 45
        }
    }
    public static let radialJitter = 0.7; public static let angleJitter = 0.45; public static let maxAspect = 1.25; public static let area = 4223.0; public static let curveSteps = 16
}
public struct PebblePoint: Equatable, Sendable {
    public var x: Double; public var y: Double
    public init(x: Double, y: Double) { self.x = x; self.y = y }
}
public struct PebbleCorner: Equatable, Sendable {
    public var ax: Double; public var ay: Double; public var vx: Double; public var vy: Double; public var bx: Double; public var by: Double
    public init(ax: Double, ay: Double, vx: Double, vy: Double, bx: Double, by: Double) { self.ax = ax; self.ay = ay; self.vx = vx; self.vy = vy; self.bx = bx; self.by = by }
}
public struct PebbleEye: Equatable, Sendable {
    public var x: Double; public var y: Double; public var width: Double; public var height: Double; public var rx: Double; public var cx: Double; public var cy: Double; public var lean: Double
    public init(x: Double, y: Double, width: Double, height: Double, rx: Double, cx: Double, cy: Double, lean: Double) { self.x = x; self.y = y; self.width = width; self.height = height; self.rx = rx; self.cx = cx; self.cy = cy; self.lean = lean }
}
public struct PebbleGaze: Equatable, Sendable {
    public var k: Double; public var gx: Double; public var gy: Double; public var eye: Double
    public init(k: Double = 0, gx: Double = 0, gy: Double = 0, eye: Double = 1) { self.k = k; self.gx = gx; self.gy = gy; self.eye = eye }
}
public struct PebbleParams: Sendable {
    public var n: Int; public var outline: [PebblePoint]; public var corner: Double; public var tilt: Double; public var side: Double; public var breath: Double; public var blinkEvery: Double; public var blinkOff: Double; public var lookEvery: Double; public var lookOff: Double; public var lookSeed: UInt32; public var bob: Double
    public init(n: Int, outline: [PebblePoint], corner: Double, tilt: Double, side: Double, breath: Double, blinkEvery: Double, blinkOff: Double, lookEvery: Double, lookOff: Double, lookSeed: UInt32, bob: Double) { self.n = n; self.outline = outline; self.corner = corner; self.tilt = tilt; self.side = side; self.breath = breath; self.blinkEvery = blinkEvery; self.blinkOff = blinkOff; self.lookEvery = lookEvery; self.lookOff = lookOff; self.lookSeed = lookSeed; self.bob = bob }
}
public struct PebbleFrame: Sendable {
    public var corners: [PebbleCorner]; public var bodyRotDeg: Double; public var eyes: [PebbleEye]
    public init(corners: [PebbleCorner], bodyRotDeg: Double, eyes: [PebbleEye]) { self.corners = corners; self.bodyRotDeg = bodyRotDeg; self.eyes = eyes }
}
private func pebbleLerp(_ a: Double, _ b: Double, _ t: Double) -> Double { a + (b - a) * t }
private func pickSides(_ q: Double) -> Int {
    if q < 0.6 { return 4 }; if q < 0.85 { return 5 }; return 6
}
private func smoothCorner(_ n: Int, _ corner: Double) -> Double {
    if n == 5 { return corner + (0.5 - corner) * 0.6 }; if n == 6 { return 0.5 }; return corner
}
private func cornersOf(_ v: [PebblePoint], _ c: Double) -> [PebbleCorner] {
    let n = v.count; return v.indices.map { i in let p = v[i]; let prev = v[(i - 1 + n) % n]; let next = v[(i + 1) % n]; return PebbleCorner(ax: p.x + (prev.x - p.x) * c, ay: p.y + (prev.y - p.y) * c, vx: p.x, vy: p.y, bx: p.x + (next.x - p.x) * c, by: p.y + (next.y - p.y) * c) }
}
private func curvePoints(_ v: [PebblePoint], _ c: Double) -> [PebblePoint] {
    let steps = PebbleShape.curveSteps; var pts: [PebblePoint] = []; pts.reserveCapacity(v.count * steps)
    for q in cornersOf(v, c) {
        for k in 0..<steps {
            let t = Double(k) / Double(steps); let u = 1 - t; pts.append(PebblePoint(x: u * u * q.ax + 2 * u * t * q.vx + t * t * q.bx, y: u * u * q.ay + 2 * u * t * q.vy + t * t * q.by))
        }
    }
    return pts
}
private func moments(_ pts: [PebblePoint]) -> (area: Double, cx: Double, cy: Double) {
    var a = 0.0; var cx = 0.0; var cy = 0.0; for i in pts.indices { let p0 = pts[i]; let p1 = pts[(i + 1) % pts.count]; let c = p0.x * p1.y - p1.x * p0.y; a += c; cx += (p0.x + p1.x) * c; cy += (p0.y + p1.y) * c }; return (abs(a / 2), cx / (3 * a), cy / (3 * a))
}
private func baseOutline(_ n: Int, _ verts: [(s: Double, d: Double)], _ rot0: Double, _ sx: Double, _ corner: Double) -> [PebblePoint] {
    var v = verts.enumerated().map { i, vert -> PebblePoint in
        let a = rot0 + (Double(i) / Double(n)) * Double.pi * 2 + vert.d * PebbleShape.angleJitter; let r = PebbleShape.radius(n) * (1 + (vert.s - 1) * PebbleShape.radialJitter); return PebblePoint(x: cos(a) * r * sx, y: (sin(a) * r) / sx)
    }
    let pts = curvePoints(v, corner); let xs = pts.map(\.x); let ys = pts.map(\.y); let w = (xs.max() ?? 0) - (xs.min() ?? 0); let h = (ys.max() ?? 0) - (ys.min() ?? 0); let limit = PebbleShape.maxAspect
    if w > h * limit {
        let k = (h * limit) / w
        v = v.map { PebblePoint(x: $0.x * k, y: $0.y) }
    } else if h > w * limit {
        let k = (w * limit) / h; v = v.map { PebblePoint(x: $0.x, y: $0.y * k) }
    }
    let m = moments(curvePoints(v, corner)); let k = (PebbleShape.area / m.area).squareRoot(); return v.map { PebblePoint(x: ($0.x - m.cx) * k, y: ($0.y - m.cy) * k) }
}
private final class PebbleParamsBox {
    let value: PebbleParams
    init(_ value: PebbleParams) { self.value = value }
}
private let pebbleParamsCache: NSCache<NSString, PebbleParamsBox> = {
    let c = NSCache<NSString, PebbleParamsBox>(); c.countLimit = 256
    return c
}()
public func pebbleParams(_ id: String) -> PebbleParams {
    let key = id.isEmpty ? "?" : id; if let cached = pebbleParamsCache.object(forKey: key as NSString) { return cached.value }; var r = PebbleRandom(seed: pebbleHash(key)); let n = pickSides(r.next()); var verts: [(s: Double, d: Double)] = []; verts.reserveCapacity(n); for _ in 0..<n { let s = 0.86 + r.next() * 0.24; let d = (r.next() - 0.5) * 0.35; _ = r.next(); verts.append((s, d)) }
    _ = r.next(); let sign: Double = r.next() < 0.5 ? -1 : 1; let tilt = (sign * pebbleLerp(6, 12, r.next())) / 57.3; _ = r.next(); let rot0 = Double.pi / 2 - Double.pi / Double(n); let sx = pebbleLerp(0.92, 1.1, r.next()); let corner = smoothCorner(n, pebbleLerp(0.34, 0.45, r.next())); let outline = baseOutline(n, verts, rot0, sx, corner); let breath = 0.5 + r.next() * 0.4; let blinkEvery = 2.8 + r.next() * 3.5; let blinkOff = r.next() * 10; let lookEvery = 2.2 + r.next() * 3; let lookOff = r.next() * 10; let bob = r.next() * 6.28; let built = PebbleParams(n: n, outline: outline, corner: corner, tilt: tilt, side: -sign, breath: breath, blinkEvery: blinkEvery, blinkOff: blinkOff, lookEvery: lookEvery, lookOff: lookOff, lookSeed: pebbleHash(key + "#l"), bob: bob); pebbleParamsCache.setObject(PebbleParamsBox(built), forKey: key as NSString); return built
}
public enum PebbleMood: String, CaseIterable, Sendable { case think, read, write, run, reply, wait }
private let pebbleMoodToolWords: [(PebbleMood, [String])] = [(.write, ["edit", "write", "patch", "replace", "insert", "create", "apply", "notebook", "rename", "move", "delete", "remove"]), (.run, ["bash", "shell", "exec", "command", "terminal", "run", "process", "script", "test", "build", "install"]), (.read, ["read", "view", "cat", "open", "grep", "search", "find", "glob", "list", "ls", "fetch", "web", "browse", "get", "query", "lookup", "inspect", "scan"])]
public func pebbleMoodFor(tool: String?, interimKind: String?, waiting: Bool) -> PebbleMood {
    if waiting { return .wait }; if interimKind == "prose" { return .reply }; let name = (tool ?? "").lowercased(); if name.isEmpty { return .think }; for (mood, words) in pebbleMoodToolWords where words.contains(where: { name.contains($0) }) { return mood }; return .run
}
private func pebbleClamp(_ v: Double, _ lo: Double, _ hi: Double) -> Double { max(lo, min(hi, v)) }
private func pebbleSmoothstep(_ t: Double) -> Double { let x = pebbleClamp(t, 0, 1); return x * x * (3 - 2 * x) }
private struct PebblePose { var tx: Double; var ty: Double; var rot: Double; var sx: Double; var sy: Double; var lx: Double; var ly: Double; var eyeL: Double; var eyeR: Double; var eyeLDy: Double; var eyeRDy: Double; var eyeLeanExtra: Double; var deformKind: Int; var deformA: Double; var deformB: Double }
private func moodPose(_ p: PebbleParams, _ t: Double, _ mood: PebbleMood) -> PebblePose {
    switch mood {
    case .think:
        let ph = t * 1.15; let sway = sin(ph); let lift = sin(ph * 0.7 + 0.8)
        return PebblePose(tx: sway * 1.1, ty: -0.9 + lift * 1.4, rot: p.side * (5.2 + sway * 3.2), sx: 1 - 0.035 * lift, sy: 1 + 0.035 * lift, lx: p.side * (6.2 + sway * 1.6), ly: -6.0 + sin(ph * 1.3) * 0.8, eyeL: 0.82, eyeR: 0.94, eyeLDy: -1.1, eyeRDy: 0.7, eyeLeanExtra: p.side * -4, deformKind: 1, deformA: ph, deformB: lift)
    case .read:
        let lineDur = 1.35; let u = t.truncatingRemainder(dividingBy: lineDur) / lineDur; let lineIdx = Int(floor(t / lineDur)) % 3
        let scanX: Double; let returnPulse: Double
        if u < 0.76 {
            let pr = u / 0.76; scanX = pebbleLerp(-8.2, 8.2, pr + 0.06 * sin(pr * Double.pi * 2)); returnPulse = 0
        } else {
            let pr = pebbleSmoothstep((u - 0.76) / 0.24); scanX = pebbleLerp(8.2, -8.2, pr); returnPulse = sin(pr * Double.pi)
        }
        let eyeS = (1 - 0.55 * returnPulse) * 0.92
        return PebblePose(tx: scanX * 0.14, ty: 1.0 - returnPulse * 0.8, rot: scanX * 0.36, sx: 1.025, sy: 0.975, lx: scanX, ly: -0.2 + Double(lineIdx) * 2.0, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: scanX * 0.45, deformKind: 2, deformA: 0, deformB: 0)
    case .write:
        let cyc = 1.55; let u = t.truncatingRemainder(dividingBy: cyc) / cyc
        func tap(_ start: Double, _ dur: Double) -> Double { (u < start || u > start + dur) ? 0 : pow(sin(((u - start) / dur) * Double.pi), 1.4) }
        let t1 = tap(0.06, 0.17); let t2 = tap(0.27, 0.17); let t3 = tap(0.48, 0.19)
        let hit = max(t1, max(t2, t3)); let tiltDir: Double = t1 > 0 ? -1 : (t2 > 0 ? 1 : (t3 > 0 ? -0.7 : 0))
        let eyeS = 0.82 - hit * 0.14
        return PebblePose(tx: tiltDir * hit * 1.2, ty: 1.2 + hit * 1.8, rot: tiltDir * hit * 6.0 + p.side * 2.0, sx: 1 + 0.06 * hit, sy: 1 - 0.06 * hit, lx: pebbleLerp(-4.5, 4.5, pebbleClamp(u / 0.72, 0, 1)) * (u < 0.76 ? 1 : 0.4), ly: 5.2 + hit * 0.9, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: tiltDir * hit * 5, deformKind: 3, deformA: tiltDir * hit, deformB: hit)
    case .run:
        let cyc = 0.92; let u = t.truncatingRemainder(dividingBy: cyc) / cyc; let amp = 0.62
        let dy: Double; let sx: Double; let sy: Double; let rot: Double; let eyeS: Double
        if u < 0.18 {
            let pr = sin((u / 0.18) * Double.pi * 0.5); dy = 2.6 * pr * amp; sx = 1 + 0.08 * pr * amp; sy = 1 - 0.08 * pr * amp; rot = 0; eyeS = 0.76
        } else if u < 0.62 {
            let pr = (u - 0.18) / 0.44; let arc = sin(pr * Double.pi); dy = -6.0 * arc * amp + 2.6 * (1 - arc) * (1 - pr); let stretch = sin(pr * Double.pi * 2) * 0.05 * amp; sx = 1 - abs(stretch) - 0.03 * arc; sy = 1 + abs(stretch) + 0.035 * arc; rot = cos(pr * Double.pi) * 5.0 * (Int(floor(t / cyc)) % 2 != 0 ? 1.0 : -1.0); eyeS = 0.82
        } else {
            let pr = (u - 0.62) / 0.38; let damp = exp(-5.5 * pr) * sin(pr * Double.pi * 1.4); dy = 2.6 * damp * amp; sx = 1 + 0.085 * damp * amp; sy = 1 - 0.085 * damp * amp; rot = 0; eyeS = 0.84
        }
        return PebblePose(tx: 0, ty: dy, rot: rot, sx: sx, sy: sy, lx: sin(t * 2.2) * 3.4, ly: -1.6 + dy * 0.25, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: rot * 0.6, deformKind: 4, deformA: dy, deformB: 0)
    case .reply:
        let ph = t * 2.7; let nod = sin(ph); let lift = max(0, nod); let eyeS = 1.06 + 0.04 * lift
        return PebblePose(tx: 0, ty: -nod * 1.6, rot: sin(ph * 0.5) * 3.4, sx: 1 - 0.038 * nod, sy: 1 + 0.038 * nod, lx: sin(ph * 0.45) * 1.8, ly: -1.2 - nod * 1.4, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: 0, deformKind: 5, deformA: ph, deformB: 0)
    case .wait:
        let cyc = 2.3; let u = t.truncatingRemainder(dividingBy: cyc) / cyc
        var hop = 0.0; var crouch = 0.0; var tilt = 0.0; var eyeOpen = 1.12
        if u < 0.08 { crouch = sin((u / 0.08) * Double.pi * 0.5) }
        else if u < 0.24 { hop = sin(((u - 0.08) / 0.16) * Double.pi) }
        else if u < 0.38 { hop = sin(((u - 0.24) / 0.14) * Double.pi) * 0.72 }
        else if u < 0.86 { let pr = (u - 0.38) / 0.48; let env = pebbleSmoothstep(pr / 0.18) * (1 - pebbleSmoothstep((pr - 0.82) / 0.18)); tilt = p.side * 9.0 * env; eyeOpen = 1.16 + 0.04 * env }
        return PebblePose(tx: tilt * 0.1, ty: crouch * 1.8 - hop * 3.8, rot: tilt + hop * p.side * 3.2, sx: 1 + crouch * 0.065 - hop * 0.045, sy: 1 - crouch * 0.065 + hop * 0.045, lx: 0, ly: -1.6 - hop * 1.5, eyeL: eyeOpen, eyeR: eyeOpen, eyeLDy: -tilt * 0.08, eyeRDy: tilt * 0.08, eyeLeanExtra: -tilt * 0.3, deformKind: 6, deformA: tilt, deformB: 0)
    }
}
private func applySoftDeform(_ px: Double, _ py: Double, _ pose: PebblePose?) -> (Double, Double) {
    guard let pose else { return (px, py) }
    switch pose.deformKind {
    case 1: let top = pebbleClamp(-py / 45, 0, 1); return (px + sin(pose.deformA + py * 0.05) * 1.3, py - top * (1.4 + 0.9 * pose.deformB))
    case 2: let bot = pebbleClamp(py / 45, 0, 1); return (px * (1 + 0.025 * bot), py + bot * 1.0)
    case 3: let top = pebbleClamp(-py / 45, 0, 1); return (px + pose.deformA * top * 3.2, py + pose.deformB * top * 2.2)
    case 4: let bot = pebbleClamp(py / 45, 0, 1); let sq = pebbleClamp(pose.deformA / 3.5, 0, 1); return (px * (1 + 0.07 * sq * bot), py - 1.6 * sq * bot)
    case 5: return (px, py + sin(pose.deformA + px * 0.04) * 1.0)
    case 6: let top = pebbleClamp(-py / 45, 0, 1); return (px + pose.deformA * 0.14 * top, py)
    default: return (px, py)
    }
}
private func lookTarget(_ p: PebbleParams, _ i: Int) -> (Double, Double) { var q = PebbleRandom(seed: p.lookSeed ^ (UInt32(truncatingIfNeeded: i &+ 1) &* 2654435761)); let r1 = q.next(); let r2 = q.next(); let r3 = q.next(); return (p.side * (3 + r1 * 6) - (r2 < 0.2 ? p.side * 8 : 0), -2 + r3 * 4) }
public func pebbleFrame(_ p: PebbleParams, t: Double, busy: Bool, gaze g: PebbleGaze = PebbleGaze(), subBot: Bool = false, mood: PebbleMood? = nil) -> PebbleFrame {
    let activeMood = mood ?? (busy ? .think : nil)
    let pose = activeMood.map { moodPose(p, t, $0) }
    let subScale = subBot ? 0.84 : 1.0
    let breathe = pose != nil ? 1.0 : (1 + 0.018 * sin(t * p.breath * Double.pi))
    let tx = (pose?.tx ?? 0.0) * subScale
    let ty = (pose?.ty ?? sin(t * 1.2 + p.bob) * 0.6) * subScale
    let scaleX = subScale * breathe * (pose?.sx ?? 1.0)
    let scaleY = subScale * breathe * (pose?.sy ?? 1.0)
    let v = p.outline.map { pt -> PebblePoint in
        let d = applySoftDeform(pt.x * scaleX, pt.y * scaleY, pose)
        return PebblePoint(x: 50 + tx + d.0, y: 50 + ty + d.1)
    }
    let c = subBot ? min(0.5, max(0.4, p.corner)) : p.corner
    let bp = (t + p.blinkOff).truncatingRemainder(dividingBy: p.blinkEvery) / p.blinkEvery
    let blink = t > 0 && bp > 0.965 ? max(0.12, abs(cos(((bp - 0.965) / 0.035) * Double.pi))) : 1.0
    var lx: Double; var ly: Double
    if let pose {
        lx = pose.lx; ly = pose.ly
    } else {
        let seg = (t + p.lookOff) / p.lookEvery; let k = floor(seg); let f = seg - k; let a = lookTarget(p, Int(k)); let b = lookTarget(p, Int(k) + 1); let e = f < 0.85 ? 0 : (1 - cos(((f - 0.85) / 0.15) * Double.pi)) / 2; lx = pebbleLerp(a.0, b.0, e); ly = pebbleLerp(a.1, b.1, e)
    }
    lx = pebbleLerp(lx, g.gx, g.k) * (subBot ? 0.85 : 1.0); ly = pebbleLerp(ly, g.gy, g.k) * (subBot ? 0.85 : 1.0)
    let w = subBot ? 4.4 : 5.0
    let baseH = subBot ? 7.6 : 9.5
    let hL = baseH * pebbleClamp(blink * g.eye * (pose?.eyeL ?? 1.0), 0.12, 1.25) * (1 + 0.08 * g.k)
    let hR = baseH * pebbleClamp(blink * g.eye * (pose?.eyeR ?? 1.0), 0.12, 1.25) * (1 + 0.08 * g.k)
    let gap = subBot ? 17.6 : 19.0
    let lean = (-p.side * (subBot ? 10.0 : 14.0) + (pose?.eyeLeanExtra ?? 0.0)) * (1 - g.k)
    let ex = 50 + tx + lx; let ey = (subBot ? 48.5 : 47.0) + ty + ly
    func mkEye(_ cx: Double, _ cy: Double, _ h: Double) -> PebbleEye { PebbleEye(x: cx - w, y: cy - h, width: w * 2, height: h * 2, rx: min(w, h), cx: cx, cy: cy, lean: lean) }
    return PebbleFrame(corners: cornersOf(v, c), bodyRotDeg: p.tilt * 57.3 + (pose?.rot ?? sin(t * 0.6 + p.bob) * 1.5), eyes: [mkEye(ex - gap / 2, ey + (pose?.eyeLDy ?? 0.0) * subScale, hL), mkEye(ex + gap / 2, ey + (pose?.eyeRDy ?? 0.0) * subScale, hR)])
}
public func pebblePath(_ corners: [PebbleCorner], transform: CGAffineTransform = .identity) -> CGPath {
    let path = CGMutablePath()
    for (i, q) in corners.enumerated() {
        let a = CGPoint(x: q.ax, y: q.ay); if i == 0 { path.move(to: a, transform: transform) } else { path.addLine(to: a, transform: transform) }; path.addQuadCurve(to: CGPoint(x: q.bx, y: q.by), control: CGPoint(x: q.vx, y: q.vy), transform: transform)
    }
    path.closeSubpath(); return path
}
public func pebbleEyePath(_ eye: PebbleEye, transform: CGAffineTransform = .identity) -> CGPath {
    let rad = eye.lean * Double.pi / 180; var t = CGAffineTransform(translationX: eye.cx, y: eye.cy).rotated(by: rad).concatenating(transform); let rect = CGRect(x: -eye.width / 2, y: -eye.height / 2, width: eye.width, height: eye.height); let r = min(eye.rx, eye.width / 2, eye.height / 2); return CGPath(roundedRect: rect, cornerWidth: r, cornerHeight: r, transform: &t)
}

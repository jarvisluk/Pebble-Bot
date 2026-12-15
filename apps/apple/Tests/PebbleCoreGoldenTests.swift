import Foundation

@main
enum PebbleCoreGoldenTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if condition {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectClose(_ actual: Double, _ expected: Double, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if abs(actual - expected) <= 1e-3 {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectCloseList(_ actual: [Double], _ expected: [Double], _ label: String) {
        guard actual.count == expected.count else {
            expectEqual(actual.count, expected.count, label + " count")
            return
        }
        for i in actual.indices {
            expectClose(actual[i], expected[i], "\(label)[\(i)]")
        }
    }

    private static func num(_ v: Any?) -> Double {
        (v as? NSNumber)?.doubleValue ?? .nan
    }

    private static func nums(_ v: Any?) -> [Double] {
        (v as? [Any] ?? []).map { num($0) }
    }

    private static func goldenURL() -> URL {
        var dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while dir.path != "/" {
            let candidate = dir.appendingPathComponent("testdata/pebble/golden.json")
            if FileManager.default.fileExists(atPath: candidate.path) { return candidate }
            dir.deleteLastPathComponent()
        }
        return URL(fileURLWithPath: "testdata/pebble/golden.json")
    }

    static func main() {
        guard let data = try? Data(contentsOf: goldenURL()),
              let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let moods = root["moods"] as? [[String: Any]],
              let avatars = root["avatars"] as? [[String: Any]],
              let cases = root["cases"] as? [[String: Any]] else {
            fputs("FAIL cannot load testdata/pebble/golden.json\n", stderr)
            exit(1)
        }

        expect(!moods.isEmpty, "golden has mood cases")
        for m in moods {
            let tool = m["tool"] as? String ?? ""
            let kind = m["interimKind"] as? String ?? ""
            let got = pebbleMoodFor(tool: tool, interimKind: kind, waiting: m["waiting"] as? Bool ?? false)
            expectEqual(got.rawValue, m["mood"] as? String ?? "", "mood \(tool)|\(kind)")
        }

        for a in avatars {
            let raw = a["avatar"] as? String ?? ""
            let id = a["id"] as? String ?? ""
            expectEqual(normalizePebbleAvatar(raw), a["normalized"] as? String ?? "", "normalize \(raw)")
            expectEqual(resolvePebbleSeed(id: id, avatar: raw), a["seed"] as? String ?? "", "seed \(id)|\(raw)")
        }

        for _ in 0..<32 {
            let v = randomPebbleAvatar()
            expectEqual(normalizePebbleAvatar(v), v, "random avatar normalizes to itself")
            expectEqual(resolvePebbleSeed(id: "bot", avatar: v), v, "random avatar is its own seed")
        }

        for c in cases {
            let seed = c["seed"] as? String ?? ""
            expectEqual(pebbleHash(seed), UInt32(num(c["hash"])), "\(seed) hash")
            guard let gp = c["params"] as? [String: Any] else { continue }
            let p = pebbleParams(seed)
            expectEqual(p.n, Int(num(gp["n"])), "\(seed) n")
            expectEqual(p.side, num(gp["side"]), "\(seed) side")
            expectEqual(p.lookSeed, UInt32(num(gp["lookSeed"])), "\(seed) lookSeed")
            expectClose(p.corner, num(gp["corner"]), "\(seed) corner")
            expectClose(p.tilt, num(gp["tilt"]), "\(seed) tilt")
            expectClose(p.breath, num(gp["breath"]), "\(seed) breath")
            expectClose(p.blinkEvery, num(gp["blinkEvery"]), "\(seed) blinkEvery")
            expectClose(p.blinkOff, num(gp["blinkOff"]), "\(seed) blinkOff")
            expectClose(p.lookEvery, num(gp["lookEvery"]), "\(seed) lookEvery")
            expectClose(p.lookOff, num(gp["lookOff"]), "\(seed) lookOff")
            expectClose(p.bob, num(gp["bob"]), "\(seed) bob")
            let outline = (gp["outline"] as? [Any] ?? []).flatMap { nums($0) }
            expectCloseList(p.outline.flatMap { [$0.x, $0.y] }, outline, "\(seed) outline")

            for (fi, f) in (c["frames"] as? [[String: Any]] ?? []).enumerated() {
                let label = "\(seed) frame \(fi) \(f["mood"] as? String ?? "")"
                var gaze = PebbleGaze()
                if let g = f["gaze"] as? [String: Any] {
                    gaze = PebbleGaze(k: num(g["k"]), gx: num(g["gx"]), gy: num(g["gy"]), eye: g["eye"] == nil ? 1 : num(g["eye"]))
                }
                let fr = pebbleFrame(
                    p,
                    t: num(f["t"]),
                    busy: f["busy"] as? Bool ?? false,
                    gaze: gaze,
                    subBot: f["subBot"] as? Bool ?? false,
                    mood: PebbleMood(rawValue: f["mood"] as? String ?? "")
                )
                let corners = (f["corners"] as? [Any] ?? []).flatMap { nums($0) }
                expectCloseList(fr.corners.flatMap { [$0.ax, $0.ay, $0.vx, $0.vy, $0.bx, $0.by] }, corners, label + " corners")
                expectClose(fr.bodyRotDeg, num(f["bodyRotDeg"]), label + " bodyRotDeg")
                let eyes = (f["eyes"] as? [Any] ?? []).flatMap { nums($0) }
                expectCloseList(fr.eyes.flatMap { [$0.cx, $0.cy, $0.width, $0.height, $0.rx, $0.lean] }, eyes, label + " eyes")
            }
        }

        print("PebbleCoreGoldenTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}

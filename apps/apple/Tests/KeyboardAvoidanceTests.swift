import CoreGraphics
import Foundation

@main
enum KeyboardAvoidanceTests {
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

    static func main() {
        let ipadLandscape = CGRect(x: 0, y: 0, width: 1194, height: 834)
        let iphonePortrait = CGRect(x: 0, y: 0, width: 393, height: 852)

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 834, width: 1194, height: 0),
                windowBounds: ipadLandscape
            ),
            false,
            "iPad floating keyboard reporting zero-height bottom rect is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 36, y: 348, width: 320, height: 340),
                windowBounds: ipadLandscape
            ),
            false,
            "iPad floating keyboard in lower-left is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 420, y: 564, width: 320, height: 270),
                windowBounds: ipadLandscape
            ),
            false,
            "iPad floating keyboard touching bottom edge is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 360, width: 1194, height: 320),
                windowBounds: ipadLandscape
            ),
            false,
            "iPad undocked/split full-width keyboard above bottom edge is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 484, width: 1194, height: 350),
                windowBounds: ipadLandscape
            ),
            true,
            "iPad docked full-width software keyboard is docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 779, width: 1194, height: 55),
                windowBounds: ipadLandscape
            ),
            true,
            "iPad docked full-width hardware keyboard candidate bar is docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 1010, y: 779, width: 164, height: 55),
                windowBounds: ipadLandscape
            ),
            false,
            "iPad compact floating shortcut pill is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 516, width: 393, height: 336),
                windowBounds: iphonePortrait
            ),
            true,
            "iPhone docked portrait keyboard is docked"
        )

        let splitViewNarrow = CGRect(x: 0, y: 0, width: 375, height: 834)
        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: -819, y: 484, width: 1194, height: 350),
                windowBounds: splitViewNarrow
            ),
            true,
            "iPad Split View narrow window with full-width docked keyboard is docked"
        )

        let slideOverNarrow = CGRect(x: 0, y: 0, width: 320, height: 834)
        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 240, y: 564, width: 320, height: 270),
                windowBounds: slideOverNarrow
            ),
            false,
            "iPad Slide Over window partially overlapped by floating keyboard is not docked"
        )

        let stageManagerWindow = CGRect(x: 0, y: 0, width: 640, height: 600)
        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: -200, y: 420, width: 1194, height: 350),
                windowBounds: stageManagerWindow
            ),
            true,
            "iPad Stage Manager window overlapped by bottom-docked full-width keyboard is docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: CGRect(x: 0, y: 834, width: 1194, height: 350),
                windowBounds: ipadLandscape
            ),
            false,
            "hidden keyboard below bottom edge is not docked"
        )

        expectEqual(
            KeyboardDockGeometry.isDockedFullWidth(
                keyboardFrameInWindow: .zero,
                windowBounds: ipadLandscape
            ),
            false,
            "zero keyboard frame is not docked"
        )

        print("KeyboardAvoidanceTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
